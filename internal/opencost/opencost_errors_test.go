package opencost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchErrorsOnNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Invalid 'window' parameter: illegal window: 7x", http.StatusBadRequest)
	}))
	defer srv.Close()

	_, err := New(srv.URL).Fetch(context.Background(), Query{Window: "7x", LabelKey: "k", LabelValue: "1"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 400") || !strings.Contains(err.Error(), "illegal window: 7x") {
		t.Fatalf("error = %v, want the HTTP status and OpenCost's reason", err)
	}
}

func TestFetchErrorsOnMalformedJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{not valid json`))
	}))
	defer srv.Close()

	_, err := New(srv.URL).Fetch(context.Background(), Query{Window: "1h", LabelKey: "k", LabelValue: "1"})
	if err == nil {
		t.Fatal("expected a decode error on malformed JSON, got nil")
	}
}

func TestFetchErrorsOnBodyCode(t *testing.T) {
	// OpenCost reports application errors as HTTP 200 with a non-200 body code.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":400,"message":"bad aggregate","data":null}`))
	}))
	defer srv.Close()

	_, err := New(srv.URL).Fetch(context.Background(), Query{Window: "1h", LabelKey: "k", LabelValue: "1"})
	if err == nil || !strings.Contains(err.Error(), "bad aggregate") {
		t.Fatalf("error = %v, want OpenCost's body-level message", err)
	}
}

func TestFetchHandlesEmptyData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"data":[]}`))
	}))
	defer srv.Close()

	res, err := New(srv.URL).Fetch(context.Background(), Query{Window: "1h", LabelKey: "k", LabelValue: "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Total != 0 || len(res.Groups) != 0 {
		t.Errorf("empty data should yield zero result, got %+v", res)
	}
}
