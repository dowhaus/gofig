package notify_test

import (
	"testing"

	"github.com/dowhaus/gofig/internal/notify"
)

type spyMailer struct {
	calls   int
	subject string
	body    string
	to      string
}

func (s *spyMailer) SendSummary(subject, body, toOverride string) error {
	s.calls++
	s.subject = subject
	s.body = body
	s.to = toOverride
	return nil
}

func TestChangesOrErrorsOnly(t *testing.T) {
	if notify.ChangesOrErrorsOnly(nil) != nil {
		t.Fatal("expected nil when wrapping nil mailer")
	}

	spy := &spyMailer{}
	m := notify.ChangesOrErrorsOnly(spy)

	// No-op ok run should be suppressed.
	if err := m.SendSummary("=== gofig [ok] (5ms) ===", "=== gofig [ok] (5ms) ===\nok: 37\nno changes needed\n", "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if spy.calls != 0 {
		t.Fatalf("expected 0 sends for no-op run, got %d", spy.calls)
	}

	// Failed run should send.
	if err := m.SendSummary("=== gofig [failed] (5ms) ===", "error: boom\n", "a@example.com"); err != nil {
		t.Fatal(err)
	}
	if spy.calls != 1 {
		t.Fatalf("expected 1 send for failed run, got %d", spy.calls)
	}

	// Changed run should send.
	if err := m.SendSummary("=== gofig [ok] (5ms) ===", "=== gofig [ok] (5ms) ===\nchanged: 2\nchanged motd\n", ""); err != nil {
		t.Fatal(err)
	}
	if spy.calls != 2 {
		t.Fatalf("expected 2 sends after changed run, got %d", spy.calls)
	}
}

func TestNewFromEnv(t *testing.T) {
	if notify.NewFromEnv(nil) != nil {
		t.Fatal("expected nil for nil getenv")
	}
	if notify.NewFromEnv(func(string) string { return "" }) != nil {
		t.Fatal("expected nil when host/from unset")
	}

	env := map[string]string{
		"GOFIG_SMTP_HOST":     "smtp.example.com",
		"GOFIG_SMTP_PORT":     "2525",
		"GOFIG_SMTP_FROM":     "gofig@example.com",
		"GOFIG_SMTP_TO":       "admin@example.com, ops@example.com",
		"GOFIG_SMTP_USER":     "gofig",
		"GOFIG_SMTP_PASSWORD": "secret",
		"GOFIG_SMTP_TLS":      "false",
	}
	if m := notify.NewFromEnv(func(k string) string { return env[k] }); m == nil {
		t.Fatal("expected non-nil mailer when configured")
	}

	env["GOFIG_SMTP_TLS"] = "true"
	if m := notify.NewFromEnv(func(k string) string { return env[k] }); m == nil {
		t.Fatal("expected non-nil mailer with implicit TLS")
	}

	env["GOFIG_SMTP_TLS"] = ""
	if m := notify.NewFromEnv(func(k string) string { return env[k] }); m == nil {
		t.Fatal("expected non-nil mailer with default STARTTLS")
	}
}
