package providers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestP1TextOnlyVision(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"Text/Only","input_modalities":["text"],"output_modalities":["text","image"]}]}`)
	}))
	defer server.Close()
	models, err := ListUpstreamModels(t.Context(), server.URL, server.Client(), nil)
	if err != nil || len(models) != 1 {
		t.Fatalf("list: %v (%d items)", err, len(models))
	}
	raw, err := json.Marshal(models[0])
	if err != nil {
		t.Fatal(err)
	}
	var evidence struct {
		Input []string `json:"input_modalities"`
	}
	if err = json.Unmarshal(raw, &evidence); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(evidence.Input, []string{"text"}) {
		t.Fatalf("catalog lost an explicit text-only restriction: %s", raw)
	}
}

func TestIncompleteCatalogIsNotMerged(t *testing.T) {
	for _, body := range []string{
		`{"data":[{"id":"x"}],"has_more":true}`,
		`{"data":[],"next_page_token":"more"}`,
		`{"data":[],"nextPageToken":"more"}`,
		`{"data":[],"next":"https://elsewhere.invalid/next"}`,
		`{"data":null}`,
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		models, err := ListUpstreamModels(t.Context(), s.URL, s.Client(), nil)
		s.Close()
		if err == nil || len(models) != 0 {
			t.Errorf("accepted incomplete response %s", body)
		}
	}
}

func TestModelListResponseShapesAndAuth(t *testing.T) {
	for _, tt := range []struct {
		body          string
		status, count int
		bad           bool
	}{
		{`{"data":[{"id":"a","name":"A"},{"id":"b"}]}`, 200, 2, false},
		{`[{"id":"a","name":"A"},{"id":"b"}]`, 200, 2, false},
		{`[]`, 200, 0, false}, {`{"data":[]}`, 200, 0, false},
		{`{"models":"bad"}`, 200, 0, true}, {`{"error":"private"}`, 401, 0, true},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer test" || r.URL.Path != "/v1/models" {
				t.Error("missing account headers or path")
			}
			w.WriteHeader(tt.status)
			fmt.Fprint(w, tt.body)
		}))
		items, err := ListUpstreamModels(t.Context(), s.URL+"/v1/models", s.Client(), http.Header{"Authorization": {"Bearer test"}})
		s.Close()
		if (err != nil) != tt.bad || len(items) != tt.count {
			t.Fatalf("unexpected listing result %d, %v", len(items), err)
		}
		if tt.count == 2 && (items[0].Name != "A" || items[1].ID != "b") {
			t.Fatal("lost upstream fields")
		}
	}
}

func TestP1TextOnlyVisionConflictingMetadata(t *testing.T) {
	for _, raw := range []string{
		`{"id":"case","input_modalities":["image"],"architecture":{"input_modalities":["text"]}}`,
		`{"id":"case","input_modalities":["text"],"modalities":{"input":["image"]}}`,
		`{"id":"case","input_modalities":["text"],"capabilities":{"vision":true}}`,
	} {
		var m UpstreamModelEntry
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
		if yes, known := m.Evidence()["vision"]; !known || yes {
			t.Errorf("missed explicit denial: %s", raw)
		}
	}
}

func TestListUpstreamModelsNilClientHasBoundedTimeout(t *testing.T) {
	if defaultModelsListClient == nil || defaultModelsListClient.Timeout <= 0 {
		t.Fatalf("defaultModelsListClient must have a positive timeout, got %+v", defaultModelsListClient)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"m1"}]}`)
	}))
	defer s.Close()
	items, err := ListUpstreamModels(t.Context(), s.URL, nil, nil)
	if err != nil || len(items) != 1 || items[0].ID != "m1" {
		t.Fatalf("ListUpstreamModels(nil client) = %v, %v", items, err)
	}
}
