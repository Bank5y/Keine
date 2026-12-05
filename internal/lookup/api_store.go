package lookup

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Bank5y/keine/internal/netguard"
	"github.com/Bank5y/keine/internal/secret"
)

// TranslationAPIProviderView is a single provider's saved configuration as
// the settings UI sees it: secrets are never echoed, only last4 and configured.
type TranslationAPIProviderView struct {
	Provider    Provider  `json:"provider"`
	DisplayName string    `json:"displayName"`
	Configured  bool      `json:"configured"`
	KeyLast4    string    `json:"keyLast4"`
	SecretLast4 string    `json:"secretLast4"`
	DeepLTier   string    `json:"deeplTier,omitempty"`
	Region      string    `json:"region"`
	UpdatedAt   time.Time `json:"updatedAt,omitempty"`
}

// TranslationAPIState is a reader's full external translation API settings.
type TranslationAPIState struct {
	MasterKey      bool                                    `json:"masterKey"`
	ActiveProvider Provider                                `json:"activeProvider"`
	Providers      map[Provider]TranslationAPIProviderView `json:"providers"`
}

// TranslationAPISummary is the lightweight active-provider summary carried in /api/me.
type TranslationAPISummary struct {
	Provider    Provider `json:"provider,omitempty"`
	DisplayName string   `json:"displayName,omitempty"`
	Configured  bool     `json:"configured"`
}

// TranslationAPIInput is what the reader submits when saving a provider.
// Leaving Key (or Secret for Youdao) empty preserves the stored value.
type TranslationAPIInput struct {
	Provider  Provider `json:"provider"`
	Key       string   `json:"key"`
	Secret    string   `json:"secret"`
	DeepLTier string   `json:"deeplTier"`
	Region    string   `json:"region"`
}

// TranslationAPIs manages encrypted per-reader translation API credentials (#278).
type TranslationAPIs struct {
	db        *pgxpool.Pool
	box       *secret.Box
	client    *http.Client
	endpoints APIEndpoints
}

// NewTranslationAPIs stores per-reader external translation API credentials and
// routes outbound calls through guard.
func NewTranslationAPIs(db *pgxpool.Pool, box *secret.Box, guard netguard.Policy, endpoints APIEndpoints) *TranslationAPIs {
	c := guard.Client()
	c.Timeout = apiCallTimeout
	return &TranslationAPIs{db: db, box: box, client: c, endpoints: endpoints}
}

func apiKeyPurpose(userID int64, p Provider) string {
	return fmt.Sprintf("translation_api:%d:%s", userID, p)
}

func apiSecretPurpose(userID int64, p Provider) string {
	return fmt.Sprintf("translation_api_secret:%d:%s", userID, p)
}

// lastFour keeps the last four characters of key, or "" if shorter than 8
// runes so half or more of a short secret is never revealed.
func lastFour(key string) string {
	r := []rune(key)
	if len(r) < 8 {
		return ""
	}
	return string(r[len(r)-4:])
}

// State returns all providers' configuration status for userID.
func (s *TranslationAPIs) State(ctx context.Context, userID int64) (TranslationAPIState, error) {
	st := TranslationAPIState{
		MasterKey: s.box != nil,
		Providers: make(map[Provider]TranslationAPIProviderView, len(Providers)),
	}
	for _, p := range Providers {
		v := TranslationAPIProviderView{Provider: p, DisplayName: p.DisplayName()}
		if p == ProviderDeepL {
			v.DeepLTier = DeepLTierFree
		}
		st.Providers[p] = v
	}
	rows, err := s.db.Query(ctx, `
		SELECT provider, coalesce(octet_length(api_key), 0) > 0, key_last4,
		       coalesce(octet_length(api_secret), 0) > 0, secret_last4,
		       deepl_tier, region, active, updated_at
		FROM translation_api_configs WHERE user_id = $1`, userID)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Provider
		var hasKey, hasSecret, active bool
		var keyLast4, secretLast4, tier, region string
		var updated time.Time
		if err := rows.Scan(&p, &hasKey, &keyLast4, &hasSecret, &secretLast4, &tier, &region, &active, &updated); err != nil {
			return st, err
		}
		if !p.Valid() {
			continue
		}
		configured := hasKey && (p != ProviderYoudao || hasSecret)
		v := TranslationAPIProviderView{
			Provider:    p,
			DisplayName: p.DisplayName(),
			Configured:  configured,
			KeyLast4:    keyLast4,
			SecretLast4: secretLast4,
			UpdatedAt:   updated,
		}
		if p == ProviderDeepL {
			v.DeepLTier = tier
		}
		if p == ProviderMicrosoft {
			v.Region = region
		}
		st.Providers[p] = v
		if active && configured {
			st.ActiveProvider = p
		}
	}
	return st, rows.Err()
}

// Summary returns the reader's active external translation API summary for /api/me.
func (s *TranslationAPIs) Summary(ctx context.Context, userID int64) (TranslationAPISummary, error) {
	var p Provider
	var hasKey, hasSecret bool
	err := s.db.QueryRow(ctx, `
		SELECT provider, coalesce(octet_length(api_key), 0) > 0, coalesce(octet_length(api_secret), 0) > 0
		FROM translation_api_configs WHERE user_id = $1 AND active`, userID).Scan(&p, &hasKey, &hasSecret)
	if errors.Is(err, pgx.ErrNoRows) {
		return TranslationAPISummary{}, nil
	}
	if err != nil {
		return TranslationAPISummary{}, err
	}
	configured := p.Valid() && hasKey && (p != ProviderYoudao || hasSecret)
	if !configured {
		return TranslationAPISummary{}, nil
	}
	return TranslationAPISummary{Provider: p, DisplayName: p.DisplayName(), Configured: true}, nil
}

// Save encrypts and stores credentials for in.Provider and sets it active.
func (s *TranslationAPIs) Save(ctx context.Context, userID int64, in TranslationAPIInput) (TranslationAPIState, error) {
	in.Key = strings.TrimSpace(in.Key)
	in.Secret = strings.TrimSpace(in.Secret)
	in.DeepLTier = strings.TrimSpace(in.DeepLTier)
	in.Region = strings.TrimSpace(in.Region)

	if !in.Provider.Valid() {
		return TranslationAPIState{}, ErrBadAPIProvider
	}
	if in.Provider == ProviderDeepL {
		if in.DeepLTier == "" {
			in.DeepLTier = DeepLTierFree
		}
		if in.DeepLTier != DeepLTierFree && in.DeepLTier != DeepLTierPro {
			return TranslationAPIState{}, ErrBadDeepLTier
		}
	} else {
		in.DeepLTier = DeepLTierFree
	}
	if in.Provider != ProviderMicrosoft {
		in.Region = ""
	}
	if s.box == nil {
		return TranslationAPIState{}, ErrMasterKeyMissing
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return TranslationAPIState{}, err
	}
	defer tx.Rollback(ctx)

	var curKey, curSecret []byte
	var curKeyLast4, curSecretLast4 string
	err = tx.QueryRow(ctx, `
		SELECT api_key, key_last4, api_secret, secret_last4
		FROM translation_api_configs WHERE user_id = $1 AND provider = $2 FOR UPDATE`,
		userID, in.Provider).Scan(&curKey, &curKeyLast4, &curSecret, &curSecretLast4)
	exists := true
	if errors.Is(err, pgx.ErrNoRows) {
		exists = false
		err = nil
	}
	if err != nil {
		return TranslationAPIState{}, err
	}

	var sealedKey []byte
	var keyLast4 string
	if in.Key != "" {
		sealedKey = s.box.Seal(in.Key, apiKeyPurpose(userID, in.Provider))
		keyLast4 = lastFour(in.Key)
	} else {
		if !exists || len(curKey) == 0 {
			return TranslationAPIState{}, ErrAPIKeyRequired
		}
		if _, err := s.box.Open(curKey, apiKeyPurpose(userID, in.Provider)); err != nil {
			return TranslationAPIState{}, ErrAPIKeyUnreadable
		}
		sealedKey, keyLast4 = curKey, curKeyLast4
	}

	var sealedSecret []byte
	var secretLast4 string
	if in.Provider == ProviderYoudao {
		if in.Secret != "" {
			sealedSecret = s.box.Seal(in.Secret, apiSecretPurpose(userID, in.Provider))
			secretLast4 = lastFour(in.Secret)
		} else {
			if !exists || len(curSecret) == 0 {
				return TranslationAPIState{}, ErrAPISecretRequired
			}
			if _, err := s.box.Open(curSecret, apiSecretPurpose(userID, in.Provider)); err != nil {
				return TranslationAPIState{}, ErrAPIKeyUnreadable
			}
			sealedSecret, secretLast4 = curSecret, curSecretLast4
		}
	}

	if _, err := tx.Exec(ctx, `UPDATE translation_api_configs SET active = false WHERE user_id = $1 AND provider <> $2 AND active`, userID, in.Provider); err != nil {
		return TranslationAPIState{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO translation_api_configs (user_id, provider, api_key, key_last4, api_secret, secret_last4, deepl_tier, region, active, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, true, now())
		ON CONFLICT (user_id, provider) DO UPDATE SET
			api_key = EXCLUDED.api_key,
			key_last4 = EXCLUDED.key_last4,
			api_secret = EXCLUDED.api_secret,
			secret_last4 = EXCLUDED.secret_last4,
			deepl_tier = EXCLUDED.deepl_tier,
			region = EXCLUDED.region,
			active = true,
			updated_at = now()`,
		userID, in.Provider, sealedKey, keyLast4, sealedSecret, secretLast4, in.DeepLTier, in.Region); err != nil {
		return TranslationAPIState{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return TranslationAPIState{}, err
	}
	return s.State(ctx, userID)
}

// Delete removes stored credentials for provider.
func (s *TranslationAPIs) Delete(ctx context.Context, userID int64, provider Provider) error {
	if !provider.Valid() {
		return ErrBadAPIProvider
	}
	tag, err := s.db.Exec(ctx, `DELETE FROM translation_api_configs WHERE user_id = $1 AND provider = $2`, userID, provider)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrAPINotConfigured
	}
	return nil
}

// TranslatorFor decrypts the reader's active provider credentials and returns a Translator.
func (s *TranslationAPIs) TranslatorFor(ctx context.Context, userID int64) (Translator, error) {
	var cfg APIConfig
	var sealedKey, sealedSecret []byte
	err := s.db.QueryRow(ctx, `
		SELECT provider, api_key, api_secret, deepl_tier, region
		FROM translation_api_configs WHERE user_id = $1 AND active`, userID).
		Scan(&cfg.Provider, &sealedKey, &sealedSecret, &cfg.DeepLTier, &cfg.Region)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &TranslateError{Reason: ReasonNoKey, Cause: ErrNoAPIKey}
	}
	if err != nil {
		return nil, err
	}
	if s.box == nil || len(sealedKey) == 0 {
		if len(sealedKey) == 0 {
			return nil, &TranslateError{Reason: ReasonNoKey, Cause: ErrNoAPIKey}
		}
		return nil, &TranslateError{Reason: ReasonInvalidKey, Cause: ErrAPIKeyUnreadable}
	}
	cfg.Key, err = s.box.Open(sealedKey, apiKeyPurpose(userID, cfg.Provider))
	if err != nil {
		return nil, &TranslateError{Reason: ReasonInvalidKey, Cause: ErrAPIKeyUnreadable}
	}
	if cfg.Provider == ProviderYoudao {
		if len(sealedSecret) == 0 {
			return nil, &TranslateError{Reason: ReasonNoKey, Cause: ErrNoAPIKey}
		}
		cfg.Secret, err = s.box.Open(sealedSecret, apiSecretPurpose(userID, cfg.Provider))
		if err != nil {
			return nil, &TranslateError{Reason: ReasonInvalidKey, Cause: ErrAPIKeyUnreadable}
		}
	}
	return NewTranslator(cfg, s.endpoints, s.client)
}
