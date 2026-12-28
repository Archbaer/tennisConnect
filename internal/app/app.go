package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"tennisconnect/internal/account"
	"tennisconnect/internal/auth"
	"tennisconnect/internal/chat"
	"tennisconnect/internal/config"
	"tennisconnect/internal/digest"
	"tennisconnect/internal/discovery"
	"tennisconnect/internal/location"
	"tennisconnect/internal/matches"
	"tennisconnect/internal/moderation"
	"tennisconnect/internal/observability"
	"tennisconnect/internal/photos"
	"tennisconnect/internal/profile"
	"tennisconnect/internal/push"
	"tennisconnect/internal/reviewer"
	"tennisconnect/internal/safety"
	"tennisconnect/internal/sessions"
	"tennisconnect/internal/storage"
)

func healthHandler(ping func(context.Context) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if err := ping(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, "unavailable\n")
			return
		}
		_, _ = io.WriteString(w, "ok\n")
	}
}

func NewMux(authSvc *auth.Service, photoSvc *photos.Service, locationSvc *location.Service, discoverySvc *discovery.Service, matchSvc *matches.Service, safetySvc *safety.Service, accountSvc *account.Service, reviewerSvc *reviewer.Service, chatSvc *chat.Service, ping func(context.Context) error) *http.ServeMux {
	mux := http.NewServeMux()
	profiles := &profile.Service{DB: authSvc.DB, AppBaseURL: authSvc.AppBaseURL}
	mux.Handle("GET /healthz", healthHandler(ping))
	mux.Handle("POST /api/v1/auth/link", http.HandlerFunc(authSvc.RequestLink))
	mux.Handle("GET /auth/verify", http.HandlerFunc(authSvc.ConfirmLink))
	mux.Handle("POST /api/v1/auth/verify", http.HandlerFunc(authSvc.VerifyLink))
	mux.Handle("POST /api/v1/auth/register", http.HandlerFunc(authSvc.Register))
	mux.Handle("POST /api/v1/auth/sign-out", http.HandlerFunc(authSvc.SignOut))
	mux.Handle("GET /api/v1/auth/session", http.HandlerFunc(authSvc.Session))
	mux.Handle("GET /api/v1/profile", authSvc.RequireUser(profiles.Get))
	mux.Handle("PUT /api/v1/profile", authSvc.RequireUser(profiles.Put))
	mux.Handle("GET /api/v1/avatars", authSvc.RequireUser(profiles.Avatars))
	mux.Handle("GET /api/v1/racquets", authSvc.RequireUser(profiles.Racquets))
	mux.Handle("POST /api/v1/photos", authSvc.RequireUser(photoSvc.Upload))
	mux.Handle("POST /api/v1/photos/{id}/process", authSvc.RequireUser(photoSvc.Process))
	mux.Handle("GET /api/v1/photos", authSvc.RequireUser(photoSvc.List))
	mux.Handle("GET /api/v1/photos/{id}/url", authSvc.RequireUser(photoSvc.URL))
	mux.Handle("PUT /api/v1/location", authSvc.RequireUser(locationSvc.Put))
	mux.Handle("GET /api/v1/location", authSvc.RequireUser(locationSvc.Get))
	mux.Handle("PUT /api/v1/location/travel", authSvc.RequireUser(locationSvc.PutTravel))
	mux.Handle("DELETE /api/v1/location/travel", authSvc.RequireUser(locationSvc.DeleteTravel))
	mux.Handle("GET /api/v1/discovery", authSvc.RequireUser(discoverySvc.Get))
	mux.Handle("GET /api/v1/discovery/{id}", authSvc.RequireUser(discoverySvc.Detail))
	mux.Handle("POST /api/v1/reactions", authSvc.RequireUser(matchSvc.CreateReaction))
	mux.Handle("GET /api/v1/likes/incoming", authSvc.RequireUser(discoverySvc.IncomingLikes))
	mux.Handle("GET /api/v1/matches", authSvc.RequireUser(matchSvc.List))
	mux.Handle("GET /api/v1/matches/{id}", authSvc.RequireUser(matchSvc.Detail))
	mux.Handle("POST /api/v1/matches/{id}/reveal", authSvc.RequireUser(matchSvc.Reveal))
	mux.Handle("GET /api/v1/matches/{id}/instagram", authSvc.RequireUser(matchSvc.Instagram))
	mux.Handle("POST /api/v1/blocks", authSvc.RequireUser(matchSvc.Block))
	mux.Handle("POST /api/v1/reports", authSvc.RequireUser(safetySvc.Report))
	mux.Handle("POST /api/v1/safety/chat-evidence", authSvc.RequireUser(safetySvc.UploadEvidence))
	mux.Handle("GET /api/v1/account/safety-notice", authSvc.RequireAccount(safetySvc.Notice))
	mux.Handle("POST /api/v1/chat/identity", authSvc.RequireUser(chatSvc.PublishIdentity))
	mux.Handle("GET /api/v1/chat/identity/me", authSvc.RequireUser(chatSvc.OwnIdentity))
	mux.Handle("GET /api/v1/chat/identity/{userId}", authSvc.RequireUser(chatSvc.GetIdentity))
	mux.Handle("PUT /api/v1/chat/prekeys", authSvc.RequireUser(chatSvc.PutBundle))
	mux.Handle("GET /api/v1/chat/bundle/{userId}", authSvc.RequireUser(chatSvc.GetBundle))
	mux.Handle("POST /api/v1/chat/consent", authSvc.RequireUser(chatSvc.Consent))
	mux.Handle("PUT /api/v1/chat/recovery", authSvc.RequireUser(chatSvc.PutRecovery))
	mux.Handle("GET /api/v1/chat/recovery", authSvc.RequireUser(chatSvc.GetRecovery))
	mux.Handle("POST /api/v1/matches/{id}/chat/request", authSvc.RequireUser(chatSvc.Request))
	mux.Handle("POST /api/v1/matches/{id}/chat/accept", authSvc.RequireUser(chatSvc.Accept))
	mux.Handle("POST /api/v1/matches/{id}/chat/decline", authSvc.RequireUser(chatSvc.Decline))
	mux.Handle("POST /api/v1/chat/messages", authSvc.RequireUser(chatSvc.Send))
	mux.Handle("GET /api/v1/chat/messages", authSvc.RequireUser(chatSvc.List))
	mux.Handle("POST /api/v1/chat/messages/ack", authSvc.RequireUser(chatSvc.Ack))
	mux.Handle("DELETE /api/v1/account", authSvc.RequireUser(accountSvc.Delete))
	mux.Handle("GET /api/v1/account/export", authSvc.RequireUser(accountSvc.Export))
	mux.Handle("GET /api/v1/account/recovery", http.HandlerFunc(authSvc.RecoveryStatus))
	mux.Handle("POST /api/v1/account/recovery", http.HandlerFunc(authSvc.Recover))
	mux.Handle("DELETE /api/v1/account/recovery", http.HandlerFunc(authSvc.ContinueDeleting))
	mux.Handle("GET /api/v1/account/appeal", authSvc.RequireAccount(accountSvc.AppealStatus))
	mux.Handle("POST /api/v1/account/appeal", authSvc.RequireAccount(accountSvc.SubmitAppeal))
	mux.Handle("POST /api/v1/reviewer/auth/link", http.HandlerFunc(reviewerSvc.RequestLink))
	mux.Handle("GET /reviewer/verify", http.HandlerFunc(reviewerSvc.ConfirmLink))
	mux.Handle("POST /api/v1/reviewer/auth/verify", http.HandlerFunc(reviewerSvc.VerifyLink))
	mux.Handle("POST /api/v1/reviewer/auth/sign-out", http.HandlerFunc(reviewerSvc.SignOut))
	mux.Handle("POST /api/v1/reviewer/mfa/enroll", http.HandlerFunc(reviewerSvc.EnrollMFA))
	mux.Handle("POST /api/v1/reviewer/mfa/verify", http.HandlerFunc(reviewerSvc.VerifyMFA))
	mux.Handle("GET /api/v1/reviewer/reports", reviewerSvc.RequireReviewer(safetySvc.List))
	mux.Handle("GET /api/v1/reviewer/reports/{id}", reviewerSvc.RequireReviewer(safetySvc.Detail))
	mux.Handle("POST /api/v1/reviewer/reports/{id}/dismiss", reviewerSvc.RequireReviewer(safetySvc.Dismiss))
	mux.Handle("POST /api/v1/reviewer/reports/{id}/ban", reviewerSvc.RequireReviewer(safetySvc.Ban))
	mux.Handle("POST /api/v1/reviewer/reports/{id}/uphold", reviewerSvc.RequireReviewer(safetySvc.Uphold))
	return mux
}

func Run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger, err := observability.New(cfg.LogLevel, cfg.LogFormat, os.Stdout)
	if err != nil {
		return err
	}
	slog.SetDefault(logger)

	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return errors.New("could not configure database connection")
	}
	defer db.Close()
	db.SetMaxOpenConns(5)
	db.SetMaxIdleConns(2)

	pingCtx, cancelPing := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelPing()
	if err := db.PingContext(pingCtx); err != nil {
		return errors.New("database is unavailable")
	}

	photoStore, err := storage.New(context.Background(), cfg)
	if err != nil {
		return err
	}
	photoSvc := &photos.Service{DB: db, AppBaseURL: cfg.AppBaseURL, Storage: photoStore}
	photoSvc.Moderator = moderation.Manual{}

	locationSvc := &location.Service{DB: db, AppBaseURL: cfg.AppBaseURL}
	if cfg.MapboxAccessToken != "" {
		locationSvc.Geocoder = location.NewMapbox(cfg.MapboxAccessToken)
	}
	pushSvc := &push.Service{
		DB: db, AppBaseURL: cfg.AppBaseURL,
		PublicKey: cfg.VAPIDPublicKey, PrivateKey: cfg.VAPIDPrivateKey, Subject: cfg.VAPIDSubject,
		AllowLoopback: !cfg.CookieSecure,
	}
	discoverySvc := &discovery.Service{DB: db}
	matchSvc := &matches.Service{DB: db, AppBaseURL: cfg.AppBaseURL,
		NotifyMatch: func(ctx context.Context, userID string) { pushSvc.NotifyKind(ctx, userID, "new_match") }}

	mailer := auth.NewMailer(cfg.ResendAPIKey, cfg.EmailFrom)
	authSvc := &auth.Service{
		DB:                 db,
		AppBaseURL:         cfg.AppBaseURL,
		EmailEncryptionKey: cfg.EmailEncryptionKey,
		EmailHMACKey:       cfg.EmailHMACKey,
		CookieSecure:       cfg.CookieSecure,
		TrustProxy:         cfg.TrustProxy,
		SendMagicLink:      mailer,
	}
	safetySvc := &safety.Service{DB: db, AppBaseURL: cfg.AppBaseURL, HMACKey: cfg.EmailHMACKey, Storage: photoStore}
	chatSvc := &chat.Service{
		DB:                 db,
		AppBaseURL:         cfg.AppBaseURL,
		EmailEncryptionKey: cfg.EmailEncryptionKey,
		NotifyChatRequest:  auth.NewNotificationMailer(cfg.ResendAPIKey, cfg.EmailFrom),
		NotifyPush: func(ctx context.Context, userID string) {
			pushSvc.NotifyKind(ctx, userID, "chat_request")
		},
	}
	accountSvc := &account.Service{DB: db, AppBaseURL: cfg.AppBaseURL}
	sessionsSvc := &sessions.Service{DB: db, AppBaseURL: cfg.AppBaseURL, Notify: func(ctx context.Context, userID, kind string) { pushSvc.NotifyKind(ctx, userID, kind) }}
	digestSvc := &digest.Service{
		DB:                 db,
		AppBaseURL:         cfg.AppBaseURL,
		EmailEncryptionKey: cfg.EmailEncryptionKey,
		EmailHMACKey:       cfg.EmailHMACKey,
		Send:               auth.NewDigestMailer(cfg.ResendAPIKey, cfg.EmailFrom),
	}
	reviewerSvc := &reviewer.Service{
		DB:                 db,
		AppBaseURL:         cfg.AppBaseURL,
		EmailEncryptionKey: cfg.EmailEncryptionKey,
		EmailHMACKey:       cfg.EmailHMACKey,
		CookieSecure:       cfg.CookieSecure,
		TrustProxy:         cfg.TrustProxy,
		SendMagicLink:      mailer,
	}
	if err := validateWebDir(cfg.WebDir); err != nil {
		return err
	}
	mux := NewMux(authSvc, photoSvc, locationSvc, discoverySvc, matchSvc, safetySvc, accountSvc, reviewerSvc, chatSvc, db.PingContext)
	mux.Handle("GET /api/v1/photo-file", http.HandlerFunc(photoStore.ServeSigned))
	mux.Handle("GET /api/v1/account/email-preferences", authSvc.RequireUser(digestSvc.GetPreferences))
	mux.Handle("PUT /api/v1/account/email-preferences", authSvc.RequireUser(digestSvc.PutPreferences))
	mux.Handle("GET /api/v1/account/email-unsubscribe", http.HandlerFunc(digestSvc.ConfirmUnsubscribe))
	mux.Handle("POST /api/v1/account/email-unsubscribe", http.HandlerFunc(digestSvc.Unsubscribe))
	mux.Handle("POST /api/v1/matches/{id}/sessions", authSvc.RequireUser(sessionsSvc.Propose))
	mux.Handle("GET /api/v1/matches/{id}/sessions", authSvc.RequireUser(sessionsSvc.ListForMatch))
	mux.Handle("POST /api/v1/sessions/{id}/accept", authSvc.RequireUser(sessionsSvc.Accept))
	mux.Handle("POST /api/v1/sessions/{id}/decline", authSvc.RequireUser(sessionsSvc.Decline))
	mux.Handle("POST /api/v1/sessions/{id}/cancel", authSvc.RequireUser(sessionsSvc.Cancel))
	mux.Handle("GET /api/v1/sessions/{id}/calendar.ics", authSvc.RequireUser(sessionsSvc.Calendar))
	mux.Handle("POST /api/v1/sessions/{id}/outcome", authSvc.RequireUser(sessionsSvc.ReportOutcome))
	mux.Handle("GET /api/v1/push/public-key", authSvc.RequireUser(pushSvc.PublicKeyHandler))
	mux.Handle("POST /api/v1/push/subscriptions", authSvc.RequireUser(pushSvc.Subscribe))
	mux.Handle("DELETE /api/v1/push/subscriptions", authSvc.RequireUser(pushSvc.Unsubscribe))
	if cfg.WebDir != "" {
		mux.Handle("/", spaHandler(cfg.WebDir))
	}
	server := &http.Server{
		Addr:              cfg.Address,
		Handler:           observability.Middleware(logger, mux),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serverError := make(chan error, 1)
	go func() {
		serverError <- server.ListenAndServe()
	}()

	cleanupTicker := time.NewTicker(time.Hour)
	defer cleanupTicker.Stop()
	for {
		select {
		case err := <-serverError:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return fmt.Errorf("HTTP server failed: %w", err)
		case <-cleanupTicker.C:
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := authSvc.CleanupExpired(cleanupCtx)
			if err == nil {
				err = reviewerSvc.CleanupExpired(cleanupCtx)
			}
			if err == nil {
				err = safetySvc.CleanupExpired(cleanupCtx)
			}
			if err == nil {
				err = chatSvc.CleanupExpired(cleanupCtx)
			}
			if err == nil {
				err = accountSvc.CleanupExpired(cleanupCtx)
			}
			cancel()
			digestCtx, digestCancel := context.WithTimeout(context.Background(), time.Minute)
			if digestErr := digestSvc.RunDue(digestCtx); digestErr != nil {
				logger.Error("digest run failed", "event", "digest.failed", "error_kind", "digest_failed")
			}
			digestCancel()
			if err != nil {
				logger.Error("cleanup failed", "event", "cleanup.failed", "error_kind", "cleanup_failed")
			}
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := server.Shutdown(shutdownCtx); err != nil {
				return errors.New("HTTP server shutdown failed")
			}
			return nil
		}
	}
}
