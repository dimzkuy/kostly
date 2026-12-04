package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const defaultHTTPTimeout = 15 * time.Second

var (
	// ErrObjectNotFound indicates the requested object does not exist in Supabase Storage.
	ErrObjectNotFound = errors.New("storage object not found")
	// ErrNotConfigured indicates Supabase Storage credentials are not configured.
	ErrNotConfigured = errors.New("supabase storage is not configured")
)

// Client defines server-side operations against a private Supabase Storage bucket.
type Client interface {
	UploadObject(ctx context.Context, bucket, objectPath, contentType string, data []byte) error
	DeleteObject(ctx context.Context, bucket, objectPath string) error
	CreateSignedURL(ctx context.Context, bucket, objectPath string, expiresIn time.Duration) (string, error)
}

// SupabaseClient interacts with Supabase Storage REST APIs using server-side credentials.
type SupabaseClient struct {
	baseURL        string
	serviceRoleKey string
	httpClient     *http.Client
}

// NewSupabaseClient creates a SupabaseClient with the given project URL and service_role key.
func NewSupabaseClient(baseURL, serviceRoleKey string) *SupabaseClient {
	return &SupabaseClient{
		baseURL:        strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		serviceRoleKey: strings.TrimSpace(serviceRoleKey),
		httpClient: &http.Client{
			Timeout: defaultHTTPTimeout,
		},
	}
}

func (c *SupabaseClient) UploadObject(ctx context.Context, bucket, objectPath, contentType string, data []byte) error {
	if c == nil || c.baseURL == "" || c.serviceRoleKey == "" {
		return ErrNotConfigured
	}

	endpoint := fmt.Sprintf("%s/storage/v1/object/%s/%s", c.baseURL, url.PathEscape(bucket), escapeObjectPath(objectPath))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("creating upload request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.serviceRoleKey)
	req.Header.Set("apikey", c.serviceRoleKey)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("x-upsert", "false")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("uploading object to storage: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return fmt.Errorf("storage upload failed (status=%d): %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
}

func (c *SupabaseClient) DeleteObject(ctx context.Context, bucket, objectPath string) error {
	if c == nil || c.baseURL == "" || c.serviceRoleKey == "" {
		return ErrNotConfigured
	}

	endpoint := fmt.Sprintf("%s/storage/v1/object/%s", c.baseURL, url.PathEscape(bucket))
	payload, err := json.Marshal(struct {
		Prefixes []string `json:"prefixes"`
	}{
		Prefixes: []string{objectPath},
	})
	if err != nil {
		return fmt.Errorf("encoding delete payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("creating delete request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.serviceRoleKey)
	req.Header.Set("apikey", c.serviceRoleKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("deleting object from storage: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrObjectNotFound
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return fmt.Errorf("storage delete failed (status=%d): %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
}

func (c *SupabaseClient) CreateSignedURL(ctx context.Context, bucket, objectPath string, expiresIn time.Duration) (string, error) {
	if c == nil || c.baseURL == "" || c.serviceRoleKey == "" {
		return "", ErrNotConfigured
	}

	ttlSec := int(expiresIn.Seconds())
	if ttlSec <= 0 {
		return "", errors.New("signed url ttl must be positive")
	}

	endpoint := fmt.Sprintf("%s/storage/v1/object/sign/%s/%s", c.baseURL, url.PathEscape(bucket), escapeObjectPath(objectPath))
	payload, err := json.Marshal(struct {
		ExpiresIn int `json:"expiresIn"`
	}{
		ExpiresIn: ttlSec,
	})
	if err != nil {
		return "", fmt.Errorf("encoding sign payload: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("creating sign request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.serviceRoleKey)
	req.Header.Set("apikey", c.serviceRoleKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("signing object url: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", fmt.Errorf("reading sign response: %w", err)
	}

	if resp.StatusCode == http.StatusNotFound {
		return "", ErrObjectNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if isNotFoundStorageBody(bodyBytes) {
			return "", ErrObjectNotFound
		}
		return "", fmt.Errorf("storage sign failed (status=%d): %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}

	var parsed struct {
		SignedURL string `json:"signedURL"`
	}
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil || strings.TrimSpace(parsed.SignedURL) == "" {
		return "", errors.New("storage sign returned empty or invalid signedURL")
	}

	return c.resolveSignedURL(parsed.SignedURL), nil
}

func (c *SupabaseClient) resolveSignedURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return trimmed
	}
	if strings.HasPrefix(trimmed, "/storage/v1/") {
		return c.baseURL + trimmed
	}
	if strings.HasPrefix(trimmed, "/object/") {
		return c.baseURL + "/storage/v1" + trimmed
	}
	return c.baseURL + "/storage/v1/" + strings.TrimLeft(trimmed, "/")
}

func escapeObjectPath(objectPath string) string {
	parts := strings.Split(strings.TrimLeft(objectPath, "/"), "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func isNotFoundStorageBody(body []byte) bool {
	lower := strings.ToLower(string(body))
	return strings.Contains(lower, "not_found") || strings.Contains(lower, "object not found")
}
