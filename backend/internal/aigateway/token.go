package aigateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

const metadataURL = "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/token"

var metadataClient = &http.Client{
	Transport: &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func metadataToken(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metadataURL, nil)
	if err != nil {
		return "", ErrProvider
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := metadataClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Metadata-Flavor") != "Google" {
		return "", ErrProvider
	}
	var token struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&token) != nil ||
		!validCredential(token.AccessToken) || !strings.EqualFold(token.TokenType, "Bearer") || token.ExpiresIn <= 0 {
		return "", ErrProvider
	}
	return token.AccessToken, nil
}
