package httpapi

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPreviewURLRefusesUnsafeTargets(t *testing.T) {
	for _, value := range []string{"javascript:alert(1)", "file:///etc/passwd", "http://user:pass@example.com/", "http://", "mailto:someone@example.com", "http://example.com/\x00"} {
		if _, err := parsePreviewURL(value); err == nil {
			t.Fatal("accepted", value)
		}
	}
	target, err := parsePreviewURL("https://example.com/page#section")
	if err != nil || target.Hostname() != "example.com" || target.Fragment != "" {
		t.Fatal(target, err)
	}
}

func TestPreviewMetadataPrefersOpenGraphAndUnescapes(t *testing.T) {
	body := `<!doctype html><html><head><title>Plain &amp; title</title><meta property="og:title" content="Graph &amp; title"><meta name="description" content=" fallback "><meta property="og:description" content="Graph description"></head></html>`
	title, description := previewMetadata(body)
	if title == nil || *title != "Graph & title" || description == nil || *description != "Graph description" {
		t.Fatal(title, description)
	}
	title, description = previewMetadata(`<html><head><title>Plain &amp; title</title><meta name="description" content="fallback"></head></html>`)
	if title == nil || *title != "Plain & title" || description == nil || *description != "fallback" {
		t.Fatal(title, description)
	}
	if value := cleanPreviewText("  ", 10); value != nil {
		t.Fatal("blank text accepted")
	}
}

func TestPreviewRefusesPrivateAddressWithoutNetwork(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := fetchPreview(ctx, "http://127.0.0.1/secret")
	if result["available"] != false || result["title"] != nil {
		t.Fatal(result)
	}
	if result["url"] != "http://127.0.0.1/secret" {
		t.Fatal(result)
	}
	if _, err := publicAddress(ctx, mustPreviewURL(t, "http://10.0.0.1/")); err == nil {
		t.Fatal("private address accepted")
	}
	if !strings.Contains(fetchPreview(ctx, "not a url")["url"].(string), "not a url") {
		t.Fatal("invalid url shape")
	}
}

func mustPreviewURL(t *testing.T, value string) *url.URL {
	t.Helper()
	target, err := parsePreviewURL(value)
	if err != nil {
		t.Fatal(err)
	}
	return target
}
