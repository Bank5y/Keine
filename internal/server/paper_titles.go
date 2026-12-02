package server

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/paper"
)

// titlePapersInBackground starts the title translator (#288): it gives
// every paper of the library its translated title on the site's
// translation model, at the site's cost, once now, each time titleSoon
// asks, and every paper.TitleRetry for those that failed or found no
// model.
func (s *Server) titlePapersInBackground() {
	s.titling = make(chan struct{}, 1)
	s.titling <- struct{}{}
	s.building.Add(1)
	go func() {
		defer s.building.Done()
		t := time.NewTicker(paper.TitleRetry)
		defer t.Stop()
		for {
			select {
			case <-s.buildCtx.Done():
				return
			case <-t.C:
			case <-s.titling:
			}
			s.translateTitles(s.buildCtx)
		}
	}()
}

// titleSoon tells the title translator there may be titles to translate.
func (s *Server) titleSoon() {
	select {
	case s.titling <- struct{}{}:
	default:
	}
}

func (s *Server) now() time.Time {
	if s.opts.Now != nil {
		return s.opts.Now()
	}
	return time.Now()
}

// translateTitles translates the titles that want it until none is left,
// the site has no translation model, or ctx is done.
func (s *Server) translateTitles(ctx context.Context) {
	keep := context.WithoutCancel(ctx)
	for ctx.Err() == nil {
		u, ok, err := s.papers.NextTitle(ctx, s.now())
		if err != nil || !ok {
			if err != nil && ctx.Err() == nil {
				slog.Warn("title not claimed", "err", err)
			}
			return
		}
		turn, err := s.models.ForTurn(ctx, assistant.TurnTranslation)
		if err != nil {
			if !errors.Is(err, assistant.ErrAssistantUnavailable) && ctx.Err() == nil {
				slog.Warn("no model for titles", "err", err)
			}
			return // tried again once one may be set up
		}
		run := assistant.Run{Turn: turn, Now: s.opts.Now, Deadline: s.opts.RunDeadline}
		translated, meta, err := assistant.TranslateTitle(ctx, run, assistant.TitleInput{Title: u.Title, Abstract: u.Abstract})
		s.recordRun(ctx, 0, assistant.TurnTranslation, turn, meta)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			runFailure(ctx, "paper title", err)
			err = s.papers.FailTitle(keep, u, s.now())
		} else {
			err = s.papers.KeepTitle(keep, u, translated)
		}
		if err != nil {
			slog.Error("title not kept", "paper", u.PaperID, "err", err)
			return
		}
	}
}
