package storage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSupabaseClientUploadDeleteAndSign(t *testing.T) {
	var uploadedPath string
	var uploadedContentType string
	var deletedPrefix string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-service-key" || r.Header.Get("apikey") != "test-service-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		switch {
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/storage/v1/object/sign/user-avatar/"):
			if strings.Contains(r.URL.Path, "missing.jpg") {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"not_found"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"signedURL": "/object/sign/user-avatar/p1/avatar.jpg?token=signed-abc",
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/storage/v1/object/user-avatar/"):
			uploadedPath = strings.TrimPrefix(r.URL.Path, "/storage/v1/object/user-avatar/")
			uploadedContentType = r.Header.Get("Content-Type")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"Key":"user-avatar/` + uploadedPath + `"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/storage/v1/object/user-avatar":
			var body struct {
				Prefixes []string `json:"prefixes"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if len(body.Prefixes) > 0 {
				deletedPrefix = body.Prefixes[0]
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewSupabaseClient(srv.URL, "test-service-key")
	ctx := context.Background()

	if err := client.UploadObject(ctx, "user-avatar", "p1/avatar.jpg", "image/jpeg", []byte("img")); err != nil {
		t.Fatalf("UploadObject failed: %v", err)
	}
	if uploadedPath != "p1/avatar.jpg" || uploadedContentType != "image/jpeg" {
		t.Fatalf("unexpected upload path=%q ct=%q", uploadedPath, uploadedContentType)
	}

	signed, err := client.CreateSignedURL(ctx, "user-avatar", "p1/avatar.jpg", 15*time.Minute)
	if err != nil {
		t.Fatalf("CreateSignedURL failed: %v", err)
	}
	wantSigned := srv.URL + "/storage/v1/object/sign/user-avatar/p1/avatar.jpg?token=signed-abc"
	if signed != wantSigned {
		t.Fatalf("expected %q, got %q", wantSigned, signed)
	}

	if _, err := client.CreateSignedURL(ctx, "user-avatar", "p1/missing.jpg", 15*time.Minute); !errors.Is(err, ErrObjectNotFound) {
		t.Fatalf("expected ErrObjectNotFound, got %v", err)
	}

	if err := client.DeleteObject(ctx, "user-avatar", "p1/avatar.jpg"); err != nil {
		t.Fatalf("DeleteObject failed: %v", err)
	}
	if deletedPrefix != "p1/avatar.jpg" {
		t.Fatalf("expected deleted prefix p1/avatar.jpg, got %q", deletedPrefix)
	}
}
