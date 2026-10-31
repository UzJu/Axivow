package inventory

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testArchive() SkillArchive {
	return SkillArchive{
		Archive: []byte("archive-bytes"),
		SHA256:  strings.Repeat("a", 64),
	}
}

func TestUploadSkillSendsBearerToken(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	exists, err := UploadSkill(context.Background(), srv.Client(), srv.URL, "tok-1", testArchive())
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("新上传应返回 exists=false")
	}
	if gotAuth != "Bearer tok-1" {
		t.Fatalf("Authorization = %q，期望 Bearer tok-1", gotAuth)
	}
}

func TestUploadSkillRejectsMissingToken(t *testing.T) {
	if _, err := UploadSkill(context.Background(), http.DefaultClient, "http://127.0.0.1:1", "", testArchive()); err == nil {
		t.Fatal("缺少令牌时应报错")
	}
}

func TestUploadSkillUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":"unauthorized"}`))
	}))
	defer srv.Close()

	_, err := UploadSkill(context.Background(), srv.Client(), srv.URL, "revoked-token", testArchive())
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("401 应返回 ErrUnauthorized，实际 %v", err)
	}
}
