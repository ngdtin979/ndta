package tools

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ngdtin979/ngdtin979agent/internal/llm"
)

const maxWebFetchBytes = 32 * 1024

var sharedWebClient = llm.NewHTTPClient(20 * time.Second)

func execWebFetch(ctx context.Context, args map[string]any) string {
	rawURL := strings.TrimSpace(strArg(args, "url"))
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return "Error: url must start with http:// or https://"
	}

	reqCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Sprintf("Error building request: %v", err)
	}
	req.Header.Set("User-Agent", "ngdtin979agent/1.0")

	resp, err := sharedWebClient.Do(req)
	if err != nil {
		return fmt.Sprintf("Error fetching %s: %v", rawURL, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWebFetchBytes+1))
	if err != nil {
		return fmt.Sprintf("Error reading body: %v", err)
	}
	truncated := len(body) > maxWebFetchBytes
	if truncated {
		body = body[:maxWebFetchBytes]
	}

	out := fmt.Sprintf("HTTP %d (%s)\n%s", resp.StatusCode, resp.Header.Get("Content-Type"), string(body))
	if truncated {
		out += "\n... (truncated)"
	}
	return out
}
