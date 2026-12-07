// Package notify builds apprun SummaryMailers that suppress no-op runs.
package notify

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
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
	switch strings.ToLower(strings.TrimSpace(getenv("GOFIG_SMTP_TLS"))) {
	case "true", "1", "yes":
		opts = append(opts, apprun.WithSMTPTLS(true))
	case "false", "0", "no":
		opts = append(opts, apprun.WithSMTPTLS(false))
	}
	return ChangesOrErrorsOnly(apprun.NewSMTPMailer(host, from, to, opts...))
}

// LoadEnvFileFromArgs scans args for --env-file flags, loads KEY=VALUE pairs
// via setenv, and defaults GOFIG_SUMMARY_EMAIL_TO from GOFIG_SMTP_TO if unset.
func LoadEnvFileFromArgs(args []string, setenv func(string, string) error, getenv func(string) string) error {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		var path string
		switch {
		case arg == "--env-file":
			if i+1 >= len(args) {
				return errors.New("--env-file requires a path")
			}
			i++
			path = args[i]
		case strings.HasPrefix(arg, "--env-file="):
			path = strings.TrimPrefix(arg, "--env-file=")
		default:
			continue
		}
		if err := loadEnvFile(path, setenv); err != nil {
			return err
		}
	}
	if to := strings.TrimSpace(getenv("GOFIG_SMTP_TO")); to != "" && strings.TrimSpace(getenv("GOFIG_SUMMARY_EMAIL_TO")) == "" {
		return setenv("GOFIG_SUMMARY_EMAIL_TO", to)
	}
	return nil
}

func loadEnvFile(path string, setenv func(string, string) error) error {
	//nolint:gosec // env file path is explicitly provided by the caller via --env-file
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read env file %s: %w", path, err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if k != "" {
			if err := setenv(k, v); err != nil {
				return fmt.Errorf("set %s from %s: %w", k, path, err)
			}
		}
	}
	return nil
}
