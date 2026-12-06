// Package notify builds apprun SummaryMailers that suppress no-op runs.
package notify

import (
	"log/slog"
	"strconv"
	"strings"

	"github.com/dowhaus/apprun"
)

type filterMailer struct {
	inner apprun.SummaryMailer
}

// ChangesOrErrorsOnly wraps inner so summary emails are sent only when the
// run reports changes, updates, or failures.
func ChangesOrErrorsOnly(inner apprun.SummaryMailer) apprun.SummaryMailer {
	if inner == nil {
		return nil
	}
	return filterMailer{inner: inner}
}

func (f filterMailer) SendSummary(subject, body, toOverride string) error {
	if !shouldSend(subject, body) {
		slog.Debug("skipping summary email: no changes or errors", "subject", subject)
		return nil
	}
	slog.Debug("sending summary email", "subject", subject)
	return f.inner.SendSummary(subject, body, toOverride)
}

func shouldSend(subject, body string) bool {
	if strings.Contains(subject, "[failed]") {
		return true
	}
	for _, marker := range []string{"\nchanged: ", "error:", "updated to ", "self-updated "} {
		if strings.Contains(body, marker) {
			return true
		}
	}
	return false
}

// NewFromEnv constructs an SMTP SummaryMailer from GOFIG_SMTP_* environment
// variables, returning nil when GOFIG_SMTP_HOST or GOFIG_SMTP_FROM is unset.
func NewFromEnv(getenv func(string) string) apprun.SummaryMailer {
	if getenv == nil {
		return nil
	}
	host := strings.TrimSpace(getenv("GOFIG_SMTP_HOST"))
	from := strings.TrimSpace(getenv("GOFIG_SMTP_FROM"))
	if host == "" || from == "" {
		return nil
	}
	var to []string
	for part := range strings.SplitSeq(getenv("GOFIG_SMTP_TO"), ",") {
		if addr := strings.TrimSpace(part); addr != "" {
			to = append(to, addr)
		}
	}
	var opts []apprun.SMTPOption
	if port, err := strconv.Atoi(strings.TrimSpace(getenv("GOFIG_SMTP_PORT"))); err == nil && port > 0 {
		opts = append(opts, apprun.WithSMTPPort(port))
	}
	if user, pass := getenv("GOFIG_SMTP_USER"), getenv("GOFIG_SMTP_PASSWORD"); user != "" {
		opts = append(opts, apprun.WithSMTPAuth(user, pass))
	}
	tlsVal := strings.ToLower(strings.TrimSpace(getenv("GOFIG_SMTP_TLS")))
	if tlsVal == "false" || tlsVal == "0" || tlsVal == "no" {
		opts = append(opts, apprun.WithSMTPTLS(false))
	} else {
		opts = append(opts, apprun.WithSMTPTLS(true))
	}
	return ChangesOrErrorsOnly(apprun.NewSMTPMailer(host, from, to, opts...))
}
