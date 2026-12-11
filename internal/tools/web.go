package tools

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ngdtin979/ngdtin979agent/internal/llm"
)

var sharedWebClient = llm.NewHTTPClient(0)

func execWebFetch(ctx context.Context, args map[string]any) string {
	rawURL := strings.TrimSpace(strArg(args, "url"))
	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return "Error: url must start with http:// or https://"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Sprintf("Error building request: %v", err)
	}
	req.Header.Set("User-Agent", "ngdtin979agent/1.0")

	resp, err := sharedWebClient.Do(req)
	if err != nil {
		return fmt.Sprintf("Error fetching %s: %v", rawURL, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Sprintf("Error reading body: %v", err)
	}

	out := fmt.Sprintf("HTTP %d (%s)\n%s", resp.StatusCode, resp.Header.Get("Content-Type"), string(body))
	return out
}
