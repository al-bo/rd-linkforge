package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/al-bo/rd-linkforge/internal/linkio"
)

type importClient struct {
	http     http.Client
	endpoint string
	token    string
}

func newImportClient(origin, token string) (*importClient, error) {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("-api must be a server URL such as http://localhost:8080")
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("set LF_ACCESS_TOKEN to the access token without the Bearer prefix")
	}
	u.Path = "/api/v1/links"
	return &importClient{
		endpoint: u.String(),
		token:    token,
		http: http.Client{
			Timeout: 10 * time.Second,
			// Never forward the bearer token or repeat a POST at a redirect location.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

var errTargetRejected = errors.New("API rejected the target")
var shortCode = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

func (c *importClient) create(ctx context.Context, target string) (string, error) {
	body, err := json.Marshal(map[string]string{"target": target})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("cannot construct API request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return "", errors.New("API request timed out")
		}
		return "", errors.New("API request failed")
	}
	defer resp.Body.Close()

	// Only target-specific failures allow the next line to be submitted.
	switch resp.StatusCode {
	case http.StatusBadRequest, http.StatusConflict, http.StatusRequestEntityTooLarge:
		return "", fmt.Errorf("%w (HTTP %d)", errTargetRejected, resp.StatusCode)
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", fmt.Errorf("check LF_ACCESS_TOKEN (HTTP %d)", resp.StatusCode)
	case http.StatusCreated:
	default:
		return "", fmt.Errorf("unexpected API status: HTTP %d", resp.StatusCode)
	}

	// A response also contains the original URL. Only emit the short code.
	const maxResponse = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	var result struct {
		Code string `json:"code"`
	}
	if err != nil || len(data) > maxResponse || json.Unmarshal(data, &result) != nil || !shortCode.MatchString(result.Code) {
		return "", errors.New("invalid link response from API")
	}
	return result.Code, nil
}

func (c *importClient) importTargets(ctx context.Context, targets []linkio.Target, logger *slog.Logger, stdout io.Writer) int {
	imported, failed := 0, 0
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			logger.ErrorContext(ctx, "import canceled", slog.Any("error", err))
			break
		}
		code, err := c.create(ctx, target.URL)
		if err != nil {
			failed++
			if errors.Is(err, errTargetRejected) {
				logger.WarnContext(ctx, "target skipped", slog.Int("line", target.Line), slog.Any("error", err))
				continue
			}
			logger.ErrorContext(ctx, "import stopped", slog.Int("line", target.Line), slog.Any("error", err))
			break
		}
		imported++
		if _, err := fmt.Fprintf(stdout, "line %d: %s\n", target.Line, code); err != nil {
			logger.ErrorContext(ctx, "write link code failed", slog.Int("line", target.Line), slog.Any("error", err))
			return 1
		}
	}
	remaining := len(targets) - imported - failed
	if _, err := fmt.Fprintf(stdout, "imported: %d\nfailed: %d\nnot attempted: %d\n", imported, failed, remaining); err != nil {
		logger.ErrorContext(ctx, "write import result failed", slog.Any("error", err))
		return 1
	}
	if failed > 0 || remaining > 0 {
		return 1
	}
	logger.InfoContext(ctx, "import finished", slog.Int("imported", imported))
	return 0
}
