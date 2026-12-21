package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/auth"
	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
	"github.com/Hemmin-AI/AI-Routing-server/internal/netguard"
	"github.com/Hemmin-AI/AI-Routing-server/internal/repository"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updatecheck"
	"github.com/Hemmin-AI/AI-Routing-server/internal/updater"
)

func notifyUpdateAvailable(
	ctx context.Context,
	settingsRepo *repository.SettingsRepo,
	authSvc *auth.Service,
	userRepo *repository.UserRepo,
	st updatecheck.Status,
) {
	sys, err := settingsRepo.GetTyped(ctx)
	if err != nil {
		log.Printf("WARNING: load notification settings: %v", err)
		return
	}
	if sys.UpdateLastNotifiedVersion == st.LatestVersion {
		return
	}
	sent := false
	if webhook := strings.TrimSpace(sys.UpdateNotifyWebhookURL); webhook != "" {
		if err := postUpdateWebhook(ctx, webhook, st); err != nil {
			log.Printf("WARNING: update webhook notification failed: %v", err)
		} else {
			sent = true
		}
	}
	if sys.UpdateNotifyEmailEnabled && sys.SMTPEnabled {
		if sendUpdateEmails(ctx, authSvc, userRepo, sys, st) {
			sent = true
		}
	}
	if sent {
		if err := settingsRepo.SetMany(context.Background(), map[string]any{
			"update_last_notified_version": st.LatestVersion,
		}); err != nil {
			log.Printf("WARNING: persist last notified version: %v", err)
		}
	}
}

func sendUpdateEmails(
	ctx context.Context,
	authSvc *auth.Service,
	userRepo *repository.UserRepo,
	sys domain.SystemSettings,
	st updatecheck.Status,
) bool {
	emails, err := userRepo.ListUpdateAdminEmails(ctx)
	if err != nil {
		log.Printf("WARNING: list update notification recipients: %v", err)
		return false
	}
	if len(emails) == 0 {
		return false
	}
	password, err := authSvc.DecryptSMTPPassword(sys)
	if err != nil {
		log.Printf("WARNING: decrypt SMTP password for update notification: %v", err)
		return false
	}
	subject := fmt.Sprintf("[AI-Routing-server] Update available: %s", st.LatestVersion)
	notes := st.ReleaseNotes
	if len(notes) > 4000 {
		notes = notes[:4000] + "..."
	}
	body := fmt.Sprintf(
		"AI-Routing-server %s is available (current version: %s).\n\nRelease: %s\nPublished: %s\n\n%s\n",
		st.LatestVersion, st.CurrentVersion, st.ReleaseURL, st.PublishedAt, notes,
	)
	sentAny := false
	for _, recipient := range emails {
		if err := auth.SendSMTPMail(ctx, sys.SMTPConfig, password, recipient, subject, body); err != nil {
			log.Printf("WARNING: update email to %s failed: %v", recipient, err)
			continue
		}
		sentAny = true
	}
	return sentAny
}

func updateWebhookPolicy() *netguard.Policy {
	raw := strings.TrimSpace(os.Getenv("UPDATE_WEBHOOK_ALLOWED_PRIVATE_CIDRS"))
	if raw == "" {
		return netguard.DefaultPolicy()
	}
	return netguard.NewPolicy(strings.Split(raw, ","))
}

func postUpdateWebhook(ctx context.Context, webhookURL string, st updatecheck.Status) error {
	parsed, err := url.Parse(webhookURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("invalid webhook URL")
	}
	policy := updateWebhookPolicy()
	if verr := policy.ValidateURL(webhookURL); verr != nil {
		return fmt.Errorf("webhook URL rejected: %w", verr)
	}
	notes := st.ReleaseNotes
	if len(notes) > 2000 {
		notes = notes[:2000] + "..."
	}
	payload := map[string]any{
		"text": fmt.Sprintf("AI-Routing-server update available: %s (current %s) %s",
			st.LatestVersion, st.CurrentVersion, st.ReleaseURL),
		"version":         st.LatestVersion,
		"current_version": st.CurrentVersion,
		"release_url":     st.ReleaseURL,
		"release_notes":   notes,
		"published_at":    st.PublishedAt,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ai-routing-server/"+st.CurrentVersion)
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DialContext: policy.DialContext,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func runScheduledUpdateLoop(
	ctx context.Context,
	settingsRepo *repository.SettingsRepo,
	checker *updatecheck.Checker,
	updaterClient *updater.Client,
) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runScheduledUpdateTick(ctx, settingsRepo, checker, updaterClient)
		}
	}
}

func runScheduledUpdateTick(
	ctx context.Context,
	settingsRepo *repository.SettingsRepo,
	checker *updatecheck.Checker,
	updaterClient *updater.Client,
) {
	sys, err := settingsRepo.GetTyped(ctx)
	if err != nil || !sys.UpdateAutoApplyEnabled {
		return
	}
	now := time.Now().UTC()
	if now.Format("15:04") != sys.UpdateAutoApplyTime {
		return
	}
	today := now.Format("2006-01-02")
	if sys.UpdateLastAutoApplyDate == today {
		return
	}
	st := checker.Status()
	if !st.UpdateAvailable || st.LatestVersion == "" {
		return
	}
	if _, err := updaterClient.Trigger(ctx, st.LatestVersion); err != nil {
		log.Printf("WARNING: scheduled update trigger failed: %v", err)
		return
	}
	if err := settingsRepo.SetMany(context.Background(), map[string]any{
		"update_last_auto_apply_date": today,
	}); err != nil {
		log.Printf("WARNING: persist scheduled update date: %v", err)
	}
	log.Printf("Scheduled update requested for %s (UTC %s)", st.LatestVersion, sys.UpdateAutoApplyTime)
}
