// Package server is Keine's HTTP API and the host of the embedded web app.
package server

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/assistant/adapters"
	"github.com/Bank5y/keine/internal/assistant/search"
	"github.com/Bank5y/keine/internal/auth"
	"github.com/Bank5y/keine/internal/course"
	"github.com/Bank5y/keine/internal/credits"
	"github.com/Bank5y/keine/internal/db"
	"github.com/Bank5y/keine/internal/dict"
	"github.com/Bank5y/keine/internal/embedding"
	"github.com/Bank5y/keine/internal/filestore"
	"github.com/Bank5y/keine/internal/lookup"
	"github.com/Bank5y/keine/internal/netguard"
	"github.com/Bank5y/keine/internal/notify"
	"github.com/Bank5y/keine/internal/paper"
	"github.com/Bank5y/keine/internal/secret"
	"github.com/Bank5y/keine/internal/storage"
)

type Options struct {
	DatabaseURL string
	// Storage keeps the course files. A *storage.Routed one can send media
	// to object storage, which the admin console then configures.
	Storage storage.Store
	// StorageDefaults are the object storage settings until an admin
	// saves some, and StorageSecret the secret key they use.
	StorageDefaults filestore.Settings
	StorageSecret   string
	// StorageAttempts is how often a configured bucket is tried at start
	// (default 15, two seconds apart).
	StorageAttempts int
	AdminUsername   string
	AdminPassword   string
	// SecureCookies marks the session cookie Secure; set it behind HTTPS.
	SecureCookies bool
	// Web is the built front end; nil serves the API only.
	Web fs.FS
	// MaxUploadBytes caps the size of a course package (default 4 GiB).
	MaxUploadBytes int64
	// Now tells the time drafts expire by (default: the system clock).
	Now func() time.Time
	// SweepInterval is how often expiring drafts are swept (default 1 hour).
	SweepInterval time.Duration
	// MasterKey encrypts stored model keys; without it no key can be saved.
	MasterKey string
	// AdapterFor builds the adapter a site model is called through (default:
	// by its interface format). Tests put a scripted model here.
	AdapterFor assistant.AdapterFor
	// SearchFor builds the search service of a web route (default: Tavily
	// and DeepSeek Search / Fetch at their own addresses). Tests put a fake
	// service here.
	SearchFor assistant.SearchFor
	// RunDeadline ends an assistant run (default assistant.DefaultDeadline),
	// kept by Now.
	RunDeadline time.Duration
	// IdleTimeout fails a silent upstream model call (default 30s).
	IdleTimeout time.Duration
	// SSEHeartbeat is how often SSE responses send a keep-alive comment
	// during silence (default 15s).
	SSEHeartbeat time.Duration
	// ExtraTools are offered to every run besides the course tools. Tests
	// put tools that fail here.
	ExtraTools []assistant.Tool
	// MaxRuns is how many assistant runs go at once (default
	// assistant.DefaultMaxRuns); one more is turned away as busy.
	MaxRuns int
	// OwnModels opens readers' own models (ADR 0010); it needs MasterKey.
	OwnModels bool
	// OwnModelNetworks are the CIDRs a reader's own model may be at besides
	// the public internet, over http too (a model on the local network).
	OwnModelNetworks []string
	// TranslationBackoff is how long a full translation waits before it
	// sends a failed batch again, times the attempt (default 2 seconds).
	TranslationBackoff time.Duration
	// RecleanRetry is how long the paper fetcher waits to clean texts
	// again (paper.Cleaning) after arXiv could not be reached (default a
	// minute).
	RecleanRetry time.Duration
	// DictionaryURL is where ECDICT's ecdict.csv and lemma.en.txt are
	// downloaded from (default: its GitHub repository at release 1.0.28).
	DictionaryURL string
	// WiktionaryURL is where English Wiktionary JSONL (.jsonl or
	// .jsonl.gz) is downloaded from (default: kaikki.org raw wiktextract
	// dump).
	WiktionaryURL string
	// MaxWiktionaryUploadBytes and MaxWiktionaryUnpackedBytes cap
	// Wiktionary uploads and decompressed streams (defaults: 4 GiB / 32 GiB).
	MaxWiktionaryUploadBytes   int64
	MaxWiktionaryUnpackedBytes int64
	// TranslationAPIEndpoints overrides external translation API URLs (for tests).
	TranslationAPIEndpoints lookup.APIEndpoints
	// WordNetURL and WordNetOMWURL override the OEWN and OMW Chinese
	// archive URLs (default: GitHub releases).
	WordNetURL    string
	WordNetOMWURL string
	// ModelsDir is where local embedding models are downloaded to (#227).
	ModelsDir string
	// Arxiv tells what arXiv says of a paper (default: arXiv itself, at
	// its pace). Tests put a fake one here.
	Arxiv paper.Source
}

type Server struct {
	opts          Options
	db            *pgxpool.Pool
	auth          *auth.Service
	courses       *course.Service
	notifications *notify.Service
	papers        *paper.Service
	// dict is the dictionary of selection translation (#258)
	dict *dict.Store
	// wordnet is WordNet semantic relations and standalone entries (#280)
	wordnet *dict.WordNetStore
	// lookupModes keeps each reader's selection translation path (#276)
	lookupModes *lookup.Modes
	// translationAPIs keeps each reader's external translation API keys (#278)
	translationAPIs *lookup.TranslationAPIs
	models          *assistant.Models
	// own keeps the readers' own models
	own *assistant.OwnModels
	// runs keeps the assistant runs within MaxRuns
	runs *assistant.Gate
	// dialogueRuns tracks active and recently finished background dialogue runs (#297)
	dialogueRuns *dialogueRuns
	// runCtx carries background exploration dialogue runs; Close cancels it and waits
	runCtx    context.Context
	stopRuns  context.CancelFunc
	runningBG sync.WaitGroup
	// credits keeps what the assistant costs each reader
	credits *credits.Service
	// staged keeps each reader's finished analysis until it is pinned
	staged *stagedAnalyses
	// generator helps users write a course manifest
	generator course.Generator
	files     storage.Store
	// filestore configures where media goes; nil when Storage is not
	// routed
	filestore *filestore.Service
	mux       *http.ServeMux
	// stopSweeping ends the periodic draft sweep
	stopSweeping context.CancelFunc
	sweeping     sync.WaitGroup
	// buildCtx carries the concept index builds, which go on in the
	// background; Close cancels it and waits for them
	buildCtx   context.Context
	stopBuilds context.CancelFunc
	building   sync.WaitGroup
	// embedding embeds passages and answers for the vector path (#227)
	embedding *embedding.Service
	// cutting asks the passage cutter to cut the versions that have no
	// passages yet; asks while it is busy fold into one more round
	cutting chan struct{}
	// fetching asks the paper fetcher to fetch the texts in its queue
	fetching chan struct{}
	// translating asks the translators to run the translations in their
	// queue
	translating chan struct{}
	// titling asks the title translator to translate the titles that
	// want it
	titling chan struct{}
	// assessing asks the assessor to assess the papers that want it
	assessing chan struct{}
}

// New connects to the database, migrates it and makes sure the deployment's
// admin account exists.
func New(ctx context.Context, opts Options) (*Server, error) {
	var box *secret.Box
	if opts.MasterKey != "" {
		var err error
		if box, err = secret.NewBox(opts.MasterKey); err != nil {
			return nil, err
		}
	}
	if opts.OwnModels && box == nil {
		return nil, errors.New("own models need a master key to seal readers' keys with")
	}
	networks, err := netguard.ParseNetworks(opts.OwnModelNetworks)
	if err != nil {
		return nil, err
	}
	pool, err := db.Open(ctx, opts.DatabaseURL)
	if err != nil {
		return nil, err
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Server{opts: opts, db: pool, auth: auth.NewService(pool), courses: course.NewService(pool, opts.Storage).WithClock(opts.Now), notifications: notify.NewService(pool), generator: course.PromptTemplate{}, files: opts.Storage, mux: http.NewServeMux()}
	if opts.Arxiv == nil {
		opts.Arxiv = paper.NewArxiv()
	}
	s.papers = paper.NewService(pool, opts.Arxiv)
	s.dict = dict.NewStore(pool)
	s.wordnet = dict.NewWordNetStore(pool)
	s.lookupModes = lookup.NewModes(pool)
	s.translationAPIs = lookup.NewTranslationAPIs(pool, box, netguard.Policy{Networks: networks}, opts.TranslationAPIEndpoints)
	if err := s.dict.ResumeDownloads(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if err := s.wordnet.ResumeDownloads(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if opts.AdapterFor == nil {
		opts.AdapterFor = adapters.For
	}
	if opts.SearchFor == nil {
		opts.SearchFor = search.For
	}
	s.models = assistant.NewModels(pool, box, opts.AdapterFor, opts.SearchFor)
	s.own = assistant.NewOwnModels(pool, box, opts.AdapterFor, opts.SearchFor, netguard.Policy{Networks: networks}, opts.OwnModels)
	if routed, ok := opts.Storage.(*storage.Routed); ok {
		s.filestore = filestore.New(pool, box, routed, opts.StorageDefaults, opts.StorageSecret)
		attempts := opts.StorageAttempts
		if attempts <= 0 {
			attempts = 15
		}
		if err := s.filestore.Start(ctx, attempts, 2*time.Second); err != nil {
			pool.Close()
			return nil, err
		}
	}
	s.runs = assistant.NewGate(opts.MaxRuns)
	s.dialogueRuns = newDialogueRuns(opts.Now)
	s.runCtx, s.stopRuns = context.WithCancel(context.Background())
	s.credits = credits.NewService(pool, opts.Now)
	s.staged = newStagedAnalyses()
	if opts.AdminUsername != "" {
		if err := s.auth.EnsureAdmin(ctx, opts.AdminUsername, opts.AdminPassword); err != nil {
			pool.Close()
			return nil, err
		}
	}
	// a build a stopped server left behind can be tried again
	if err := s.courses.FailInterruptedConceptIndexes(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	s.buildCtx, s.stopBuilds = context.WithCancel(context.Background())
	s.embedding = embedding.New(pool, box, opts.ModelsDir)
	s.embedInBackground()
	s.cutPassagesInBackground()
	if err := s.papers.ResumeFetches(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	// made before the fetcher, which asks the translators too (a text
	// cleaned again)
	s.translating = make(chan struct{}, translatingAtOnce)
	s.fetchPapersInBackground()
	// texts and translations made by older rules, before the translations go on
	if err := s.papers.RefreshTranslations(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if err := s.papers.ResumeTranslations(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	s.translatePapersInBackground()
	s.titlePapersInBackground()
	s.assessPapersInBackground()
	s.routes()
	s.sweepPeriodically()
	return s, nil
}

func (s *Server) Close() {
	s.stopSweeping()
	s.sweeping.Wait()
	s.stopRuns()
	s.runningBG.Wait()
	s.stopBuilds()
	s.building.Wait()
	if s.filestore != nil {
		s.filestore.Close()
	}
	s.db.Close()
}

// cutPassagesInBackground starts the passage cutter (#223): it cuts the
// passages of every course version that has none, once now (versions from
// before passages were) and again each time newVersion asks.
func (s *Server) cutPassagesInBackground() {
	s.cutting = make(chan struct{}, 1)
	s.cutting <- struct{}{}
	s.building.Add(1)
	go func() {
		defer s.building.Done()
		for {
			select {
			case <-s.buildCtx.Done():
				return
			case <-s.cutting:
				if err := s.courses.CutMissingPassages(s.buildCtx); err != nil && s.buildCtx.Err() == nil {
					slog.Warn("passages not cut", "err", err)
				}
				s.embedSoon()
			}
		}
	}()
}

// fetchPapersInBackground starts the paper fetcher: it fetches the texts
// in the queue, one at a time (every request to arXiv goes through one
// gate anyway), then cleans again those cleaned by an older cleaning, once
// now and again each time fetchSoon asks.
func (s *Server) fetchPapersInBackground() {
	s.fetching = make(chan struct{}, 1)
	s.fetching <- struct{}{}
	s.building.Add(1)
	go func() {
		defer s.building.Done()
		for {
			select {
			case <-s.buildCtx.Done():
				return
			case <-s.fetching:
				for {
					more, err := s.papers.FetchNext(s.buildCtx, s.files)
					if err != nil && s.buildCtx.Err() == nil {
						slog.Warn("paper fetch failed", "err", err)
					}
					s.assessSoon() // a shared text it fetched is assessed anew
					if !more || s.buildCtx.Err() != nil {
						break
					}
				}
				// then the texts cleaned by an older cleaning, cleaned again
				for s.buildCtx.Err() == nil {
					more, err := s.papers.RecleanNext(s.buildCtx)
					if err != nil && s.buildCtx.Err() == nil {
						slog.Warn("paper text not cleaned again", "err", err)
						// arXiv out of reach a moment: the pass goes on in a minute
						retry := s.opts.RecleanRetry
						if retry <= 0 {
							retry = time.Minute
						}
						time.AfterFunc(retry, s.fetchSoon)
					}
					if !more || err != nil {
						break
					}
					// its translation may have units to translate again
					s.translateSoon()
				}
			}
		}
	}()
}

// fetchSoon tells the paper fetcher there may be texts to fetch.
func (s *Server) fetchSoon() {
	select {
	case s.fetching <- struct{}{}:
	default:
	}
}

// newVersion tells the passage cutter a course may have a new version.
func (s *Server) newVersion() {
	select {
	case s.cutting <- struct{}{}:
	default: // a round is asked for already
	}
}

// sweepPeriodically runs SweepDrafts every SweepInterval until Close.
func (s *Server) sweepPeriodically() {
	every := s.opts.SweepInterval
	if every <= 0 {
		every = time.Hour
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.stopSweeping = cancel
	s.sweeping.Add(1)
	go func() {
		defer s.sweeping.Done()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if err := s.SweepDrafts(ctx); err != nil && ctx.Err() == nil {
					slog.Warn("draft sweep failed", "err", err)
				}
			}
		}
	}()
}

// SweepDrafts reminds the owners of drafts about to expire and deletes
// expired drafts with their files, as of Options.Now. It runs periodically
// on its own; tests call it to sweep at a time of their choosing.
func (s *Server) SweepDrafts(ctx context.Context) error {
	return s.courses.SweepDrafts(ctx)
}

func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	s.mux.HandleFunc("POST /api/session", s.login)
	s.mux.HandleFunc("DELETE /api/session", s.logout)
	s.mux.HandleFunc("GET /api/me", s.signedIn(s.me))
	s.mux.HandleFunc("PUT /api/me/password", s.signedIn(s.changePassword))
	s.mux.HandleFunc("PUT /api/me/lookup", s.signedIn(s.setLookupMode))
	s.mux.HandleFunc("PUT /api/me/analysis-settings", s.signedIn(s.setAnalysisSettings))
	s.mux.HandleFunc("GET /api/me/translation-api", s.signedIn(s.getTranslationAPI))
	s.mux.HandleFunc("PUT /api/me/translation-api", s.signedIn(s.saveTranslationAPI))
	s.mux.HandleFunc("DELETE /api/me/translation-api/{provider}", s.signedIn(s.deleteTranslationAPI))
	s.mux.HandleFunc("POST /api/me/ai-notice", s.signedIn(s.readNotice))
	s.mux.HandleFunc("GET /api/me/own-model", s.signedIn(s.getOwnModel))
	s.mux.HandleFunc("GET /api/me/own-model/options", s.signedIn(s.ownModelOptions))
	s.mux.HandleFunc("PUT /api/me/own-model", s.signedIn(s.saveOwnModel))
	s.mux.HandleFunc("POST /api/me/own-model/fetch", s.signedIn(s.fetchOwnModels))
	s.mux.HandleFunc("DELETE /api/me/own-model", s.signedIn(s.deleteOwnModel))
	s.mux.HandleFunc("PUT /api/me/own-model/use", s.signedIn(s.useOwnModel))
	s.mux.HandleFunc("POST /api/users", s.createUser)
	s.mux.HandleFunc("GET /api/site", s.getSite)
	s.mux.HandleFunc("PUT /api/site", s.adminOnly(s.putSite))
	s.mux.HandleFunc("GET /api/admin/storage", s.adminOnly(s.getStorage))
	s.mux.HandleFunc("PUT /api/admin/storage", s.adminOnly(s.putStorage))
	s.mux.HandleFunc("POST /api/admin/storage/test", s.adminOnly(s.testStorage))
	s.mux.HandleFunc("POST /api/admin/storage/migration", s.adminOnly(s.startMigration))
	s.mux.HandleFunc("DELETE /api/admin/storage/migration", s.adminOnly(s.cancelMigration))
	s.mux.HandleFunc("GET /api/admin/users", s.adminOnly(s.listUsers))
	s.mux.HandleFunc("GET /api/admin/models", s.adminOnly(s.listModels))
	s.mux.HandleFunc("POST /api/admin/models", s.adminOnly(s.createModel))
	s.mux.HandleFunc("POST /api/admin/models/batch", s.adminOnly(s.createModelsBatch))
	s.mux.HandleFunc("POST /api/admin/models/fetch", s.adminOnly(s.fetchAdminModels))
	s.mux.HandleFunc("PUT /api/admin/models/{id}", s.adminOnly(s.updateModel))
	s.mux.HandleFunc("DELETE /api/admin/models/{id}", s.adminOnly(s.deleteModel))
	s.mux.HandleFunc("PUT /api/admin/turns/{kind}", s.adminOnly(s.setTurnModel))
	s.mux.HandleFunc("PUT /api/admin/tavily", s.adminOnly(s.setTavily))
	s.mux.HandleFunc("DELETE /api/admin/tavily", s.adminOnly(s.clearTavily))
	s.mux.HandleFunc("PUT /api/admin/users/{id}", s.adminOnly(s.updateUser))
	s.mux.HandleFunc("GET /api/admin/plans", s.adminOnly(s.listPlans))
	s.mux.HandleFunc("POST /api/admin/plans", s.adminOnly(s.createPlan))
	s.mux.HandleFunc("PUT /api/admin/plans/{id}", s.adminOnly(s.updatePlan))
	s.mux.HandleFunc("DELETE /api/admin/plans/{id}", s.adminOnly(s.deletePlan))
	s.mux.HandleFunc("PUT /api/admin/plans/{id}/default", s.adminOnly(s.setDefaultPlan))
	s.mux.HandleFunc("GET /api/admin/usage", s.adminOnly(s.siteUsage))
	s.mux.HandleFunc("GET /api/admin/usage/users", s.adminOnly(s.readersUsage))
	s.mux.HandleFunc("GET /api/admin/usage/users/{id}", s.adminOnly(s.readerUsage))
	s.mux.HandleFunc("PUT /api/admin/users/{id}/password", s.adminOnly(s.resetPassword))
	s.mux.HandleFunc("PUT /api/admin/users/{id}/exploration-quota", s.adminOnly(s.setUserExplorationQuota))
	s.mux.HandleFunc("DELETE /api/admin/users/{id}/exploration-files", s.adminOnly(s.clearUserExplorationFiles))
	s.mux.HandleFunc("POST /api/courses", s.signedIn(s.uploadCourse))
	s.mux.HandleFunc("GET /api/courses/{id}", s.signedIn(s.getCourse))
	s.mux.HandleFunc("DELETE /api/courses/{id}", s.signedIn(s.deleteCourse))
	s.mux.HandleFunc("PUT /api/courses/{id}/package", s.signedIn(s.updateCoursePackage))
	s.mux.HandleFunc("GET /api/courses/{id}/cover", s.signedIn(s.courseCover))
	s.mux.HandleFunc("GET /api/courses/{id}/draft", s.signedIn(s.getDraft))
	s.mux.HandleFunc("DELETE /api/courses/{id}/draft", s.signedIn(s.discardDraft))
	s.mux.HandleFunc("POST /api/courses/{id}/draft/ops", s.signedIn(s.addDraftOp))
	s.mux.HandleFunc("POST /api/courses/{id}/draft/undo", s.signedIn(s.undoDraftOp))
	s.mux.HandleFunc("POST /api/courses/{id}/draft/commit", s.signedIn(s.commitDraft))
	s.mux.HandleFunc("POST /api/courses/{id}/draft/uploads", s.signedIn(s.startDraftUpload))
	s.mux.HandleFunc("PUT /api/courses/{id}/draft/uploads/{upload}/files/{path...}", s.signedIn(s.putDraftFile))
	s.mux.HandleFunc("GET /api/courses/{id}/draft/lessons/{lesson}", s.signedIn(s.previewDraftLesson))
	s.mux.HandleFunc("GET /api/courses/{id}/draft/files/{path...}", s.signedIn(s.draftFile))
	s.mux.HandleFunc("GET /api/courses/{id}/lessons/{lesson}", s.signedIn(s.getLesson))
	s.mux.HandleFunc("POST /api/courses/{id}/lessons/{lesson}/visit", s.signedIn(s.visitLesson))
	s.mux.HandleFunc("PUT /api/courses/{id}/lessons/{lesson}/progress", s.signedIn(s.setProgress))
	s.mux.HandleFunc("GET /api/courses/{id}/lessons/{lesson}/annotations", s.signedIn(s.listAnnotations))
	s.mux.HandleFunc("POST /api/courses/{id}/lessons/{lesson}/annotations", s.signedIn(s.createAnnotation))
	s.mux.HandleFunc("GET /api/courses/{id}/lessons/{lesson}/previous-texts", s.signedIn(s.listPreviousTexts))
	s.mux.HandleFunc("GET /api/courses/{id}/lessons/{lesson}/suggestions", s.signedIn(s.listSuggestions))
	s.mux.HandleFunc("POST /api/courses/{id}/lessons/{lesson}/analysis", s.signedIn(s.analyze))
	s.mux.HandleFunc("GET /api/courses/{id}/lessons/{lesson}/explorations", s.signedIn(s.listExplorations))
	s.mux.HandleFunc("POST /api/courses/{id}/lessons/{lesson}/explorations", s.signedIn(s.pinExploration))
	s.mux.HandleFunc("GET /api/explorations/runs", s.signedIn(s.listDialogueRuns))
	s.mux.HandleFunc("GET /api/explorations/recent", s.signedIn(s.recentExplorations))
	s.mux.HandleFunc("GET /api/explorations/sidebar", s.signedIn(s.explorationSidebar))
	s.mux.HandleFunc("GET /api/exploration-projects/{kind}/{id}", s.signedIn(s.showExplorationProject))
	s.mux.HandleFunc("POST /api/exploration-projects", s.signedIn(s.createExplorationProject))
	s.mux.HandleFunc("PATCH /api/exploration-projects/{id}", s.signedIn(s.renameExplorationProject))
	s.mux.HandleFunc("DELETE /api/exploration-projects/{id}", s.signedIn(s.deleteExplorationProject))
	s.mux.HandleFunc("POST /api/explorations/free", s.signedIn(s.createFreeExploration))
	s.mux.HandleFunc("GET /api/explorations/{id}", s.signedIn(s.showExploration))
	s.mux.HandleFunc("PATCH /api/explorations/{id}", s.signedIn(s.updateExploration))
	s.mux.HandleFunc("DELETE /api/explorations/{id}", s.signedIn(s.deleteExploration))
	s.mux.HandleFunc("GET /api/explorations/{id}/run", s.signedIn(s.getExplorationRun))
	s.mux.HandleFunc("GET /api/explorations/{id}/run/stream", s.signedIn(s.streamExplorationRun))
	s.mux.HandleFunc("POST /api/explorations/{id}/run/stop", s.signedIn(s.stopExplorationRun))
	s.mux.HandleFunc("GET /api/explorations/{id}/runs/{run}/stream", s.signedIn(s.streamExplorationRunByID))
	s.mux.HandleFunc("POST /api/explorations/{id}/runs/{run}/stop", s.signedIn(s.stopExplorationRunByID))
	s.mux.HandleFunc("POST /api/explorations/{id}/turns", s.signedIn(s.askTurn))
	s.mux.HandleFunc("POST /api/explorations/{id}/turns/{turn}/retry", s.signedIn(s.retryTurn))
	s.mux.HandleFunc("POST /api/explorations/{id}/nodes", s.signedIn(s.openNode))
	s.mux.HandleFunc("DELETE /api/explorations/{id}/nodes/{node}", s.signedIn(s.deleteNode))
	s.mux.HandleFunc("GET /api/exploration-files", s.signedIn(s.listExplorationLibraryFiles))
	s.mux.HandleFunc("GET /api/explorations/{id}/files/{file}", s.signedIn(s.getExplorationFile))
	s.mux.HandleFunc("DELETE /api/explorations/{id}/files/{file}", s.signedIn(s.deleteExplorationFileSnapshot))
	s.mux.HandleFunc("DELETE /api/explorations/{id}/files", s.signedIn(s.deleteExplorationFilePath))
	s.mux.HandleFunc("POST /api/explorations/{id}/reports", s.signedIn(s.generateReport))
	s.mux.HandleFunc("GET /api/explorations/{id}/reports", s.signedIn(s.listReports))
	s.mux.HandleFunc("GET /api/explorations/{id}/reports/{version}", s.signedIn(s.showReport))
	s.mux.HandleFunc("GET /api/explorations/{id}/reports/{version}/markdown", s.signedIn(s.downloadReport))
	s.mux.HandleFunc("PATCH /api/annotations/{id}", s.signedIn(s.restyleAnnotation))
	s.mux.HandleFunc("DELETE /api/annotations/{id}", s.signedIn(s.deleteAnnotation))
	s.mux.HandleFunc("POST /api/annotations/{id}/place", s.signedIn(s.placeAnnotation))
	s.mux.HandleFunc("POST /api/annotations/{id}/excerpt", s.signedIn(s.keepAsExcerpt))
	s.mux.HandleFunc("PUT /api/annotations/{id}/note", s.signedIn(s.writeNote))
	s.mux.HandleFunc("DELETE /api/annotations/{id}/note", s.signedIn(s.deleteNote))
	s.mux.HandleFunc("GET /api/courses/{id}/files/{path...}", s.signedIn(s.courseFile))
	s.mux.HandleFunc("POST /api/courses/{id}/publish-request", s.signedIn(s.courseAction(s.requestPublish)))
	s.mux.HandleFunc("DELETE /api/courses/{id}/publish-request", s.signedIn(s.courseAction(s.withdrawPublish)))
	s.mux.HandleFunc("POST /api/courses/{id}/update-requests", s.signedIn(s.submitUpdate))
	s.mux.HandleFunc("GET /api/courses/{id}/update-requests", s.signedIn(s.myUpdateRequests))
	s.mux.HandleFunc("DELETE /api/courses/{id}/update-requests/{request}", s.signedIn(s.withdrawUpdate))
	s.mux.HandleFunc("GET /api/admin/reviews", s.adminOnly(s.listReviews))
	s.mux.HandleFunc("POST /api/admin/reviews/{id}/approve", s.adminOnly(s.approveReview))
	s.mux.HandleFunc("POST /api/admin/reviews/{id}/reject", s.adminOnly(s.rejectReview))
	s.mux.HandleFunc("POST /api/admin/courses/{id}/publish", s.adminOnly(s.courseAction(s.adminPublish)))
	s.mux.HandleFunc("POST /api/admin/courses/{id}/unpublish", s.adminOnly(s.courseAction(s.adminUnpublish)))
	s.mux.HandleFunc("PATCH /api/admin/courses/{id}", s.adminOnly(s.adminEditCourse))
	s.mux.HandleFunc("GET /api/admin/concept-indexes", s.adminOnly(s.listConceptIndexes))
	s.mux.HandleFunc("GET /api/admin/courses/{id}/concept-index", s.adminOnly(s.showConceptIndex))
	s.mux.HandleFunc("POST /api/admin/courses/{id}/concept-index", s.adminOnly(s.buildConceptIndex))
	s.mux.HandleFunc("POST /api/admin/courses/{id}/concept-index/recall", s.adminOnly(s.recallConceptIndex))
	s.mux.HandleFunc("POST /api/admin/courses/{id}/concept-index/lessons/{key}", s.adminOnly(s.retryConceptLesson))
	s.mux.HandleFunc("GET /api/admin/courses/{id}/concept-index/concepts", s.adminOnly(s.showIndexConcepts))
	s.mux.HandleFunc("GET /api/admin/courses/{id}/concept-index/tree", s.adminOnly(s.showIndexTree))
	s.mux.HandleFunc("GET /api/admin/courses/{id}/concept-index/sections", s.adminOnly(s.listIndexSections))
	s.mux.HandleFunc("GET /api/admin/embedding", s.adminOnly(s.showEmbedding))
	s.mux.HandleFunc("PUT /api/admin/embedding/external", s.adminOnly(s.saveExternalEmbedding))
	s.mux.HandleFunc("PUT /api/admin/embedding/local", s.adminOnly(s.useLocalEmbedding))
	s.mux.HandleFunc("PUT /api/admin/embedding/off", s.adminOnly(s.turnOffEmbedding))
	s.mux.HandleFunc("POST /api/admin/embedding/download", s.adminOnly(s.downloadEmbeddingModel))
	s.mux.HandleFunc("GET /api/admin/courses/{id}/concept-index/revisions", s.adminOnly(s.listRevisions))
	s.mux.HandleFunc("PUT /api/admin/courses/{id}/concept-index/revisions/concept", s.adminOnly(s.reviseConcept))
	s.mux.HandleFunc("POST /api/admin/courses/{id}/concept-index/revisions/new", s.adminOnly(s.addConcept))
	s.mux.HandleFunc("POST /api/admin/courses/{id}/concept-index/revisions/exclude", s.adminOnly(s.excludeFromRecall))
	s.mux.HandleFunc("DELETE /api/admin/courses/{id}/concept-index/revisions/{rid}", s.adminOnly(s.deleteRevision))
	s.mux.HandleFunc("POST /api/admin/courses/{id}/concept-index/revisions/{rid}/confirm", s.adminOnly(s.confirmRevision))
	s.mux.HandleFunc("GET /api/library", s.signedIn(s.library))
	s.mux.HandleFunc("POST /api/papers", s.signedIn(s.addPaper))
	s.mux.HandleFunc("GET /api/papers", s.signedIn(s.listPapers))
	s.mux.HandleFunc("GET /api/papers/{id}", s.signedIn(s.getPaper))
	s.mux.HandleFunc("POST /api/papers/{id}/text", s.signedIn(s.requestPaperText))
	s.mux.HandleFunc("GET /api/papers/{id}/text", s.signedIn(s.readPaperText))
	s.mux.HandleFunc("PUT /api/papers/{id}/reading", s.signedIn(s.setPaperReading))
	s.mux.HandleFunc("GET /api/papers/{id}/annotations", s.signedIn(s.listPaperAnnotations))
	s.mux.HandleFunc("POST /api/papers/{id}/annotations", s.signedIn(s.createPaperAnnotation))
	s.mux.HandleFunc("POST /api/papers/{id}/analysis", s.signedIn(s.analyzePaper))
	s.mux.HandleFunc("GET /api/papers/{id}/explorations", s.signedIn(s.listPaperExplorations))
	s.mux.HandleFunc("POST /api/papers/{id}/explorations", s.signedIn(s.pinPaperExploration))
	s.mux.HandleFunc("GET /api/papers/{id}/texts/{text}/files/{name}", s.signedIn(s.paperFile))
	s.mux.HandleFunc("POST /api/papers/{id}/assessment", s.signedIn(s.assessPaper))
	s.mux.HandleFunc("GET /api/papers/{id}/translation", s.signedIn(s.showPaperTranslation))
	s.mux.HandleFunc("POST /api/papers/{id}/translation", s.signedIn(s.startPaperTranslation))
	s.mux.HandleFunc("GET /api/papers/{id}/translation/text", s.signedIn(s.readPaperTranslation))
	s.mux.HandleFunc("POST /api/papers/{id}/translation/continue", s.signedIn(s.continuePaperTranslation))
	s.mux.HandleFunc("POST /api/papers/{id}/translation/units/{unit}/retry", s.signedIn(s.retryPaperTranslationUnit))
	s.mux.HandleFunc("POST /api/papers/{id}/translation/update", s.signedIn(s.updatePaperTranslation))
	s.mux.HandleFunc("POST /api/papers/{id}/translation/redo", s.adminOnly(s.redoPaperTranslation))
	s.mux.HandleFunc("POST /api/papers/{id}/lookup", s.signedIn(s.lookUp))
	s.mux.HandleFunc("POST /api/papers/{id}/lookup/translation", s.signedIn(s.translateSelection))
	s.mux.HandleFunc("GET /api/admin/dictionary", s.adminOnly(s.dictionaryState))
	s.mux.HandleFunc("POST /api/admin/dictionary/download", s.adminOnly(s.downloadDictionary))
	s.mux.HandleFunc("POST /api/admin/dictionary/upload", s.adminOnly(s.uploadDictionary))
	s.mux.HandleFunc("GET /api/admin/dictionary/wiktionary", s.adminOnly(s.wiktionaryState))
	s.mux.HandleFunc("POST /api/admin/dictionary/wiktionary/download", s.adminOnly(s.downloadWiktionary))
	s.mux.HandleFunc("POST /api/admin/dictionary/wiktionary/upload", s.adminOnly(s.uploadWiktionary))
	s.mux.HandleFunc("GET /api/admin/dictionary/wordnet", s.adminOnly(s.wordnetState))
	s.mux.HandleFunc("POST /api/admin/dictionary/wordnet/download", s.adminOnly(s.downloadWordNet))
	s.mux.HandleFunc("POST /api/admin/dictionary/wordnet/upload", s.adminOnly(s.uploadWordNet))
	s.mux.HandleFunc("GET /api/my/papers", s.signedIn(s.myPapers))
	s.mux.HandleFunc("POST /api/courses/{id}/subscribe", s.signedIn(s.courseAction(s.subscribe)))
	s.mux.HandleFunc("DELETE /api/courses/{id}/subscribe", s.signedIn(s.courseAction(s.unsubscribe)))
	s.mux.HandleFunc("GET /api/my/courses", s.signedIn(s.myCourses))
	s.mux.HandleFunc("GET /api/my/annotations", s.signedIn(s.myAnnotations))
	s.mux.HandleFunc("GET /api/my/annotations/export", s.signedIn(s.exportNotes))
	s.mux.HandleFunc("GET /api/notifications", s.signedIn(s.listNotifications))
	s.mux.HandleFunc("GET /api/notifications/unread-count", s.signedIn(s.unreadNotifications))
	s.mux.HandleFunc("POST /api/notifications/read-all", s.signedIn(s.readAllNotifications))
	s.mux.HandleFunc("POST /api/notifications/{id}/read", s.signedIn(s.readNotification))
	s.mux.HandleFunc("POST /api/notifications/{id}/dismiss", s.signedIn(s.dismissNotification))
	s.mux.HandleFunc("GET /api/manifest/prompt", s.signedIn(s.manifestPrompt))
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "接口不存在")
	})
	if s.opts.Web != nil {
		s.mux.Handle("/", spa(s.opts.Web))
	}
}
