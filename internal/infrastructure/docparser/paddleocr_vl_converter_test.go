package docparser

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

func TestPaddleOCRVLTimeoutConfig(t *testing.T) {
	for _, tt := range []struct {
		name, value string
		want        time.Duration
	}{
		{"unset", "", 1000 * time.Second},
		{"empty", "", 1000 * time.Second},
		{"whitespace", "  ", 1000 * time.Second},
		{"seconds", "5400s", 90 * time.Minute},
		{"minutes", "90m", 90 * time.Minute},
		{"trimmed", " 90m ", 90 * time.Minute},
		{"invalid", "invalid", 1000 * time.Second},
		{"unitless", "5400", 1000 * time.Second},
		{"zero", "0s", 1000 * time.Second},
		{"negative", "-1s", 1000 * time.Second},
		{"overflow", "999999999999999999999h", 1000 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("WEKNORA_PADDLEOCR_VL_TIMEOUT", tt.value)
			if tt.name == "unset" {
				if err := os.Unsetenv("WEKNORA_PADDLEOCR_VL_TIMEOUT"); err != nil {
					t.Fatal(err)
				}
			}
			reader := NewPaddleOCRVLReader(nil)
			if reader.timeout != tt.want {
				t.Fatalf("timeout = %s, want %s", reader.timeout, tt.want)
			}
		})
	}
}

func TestPaddleOCRVLRecognitionSettings(t *testing.T) {
	configured := NewPaddleOCRVLReader(map[string]string{
		"paddleocr_vl_use_ocr_for_image_block": "true",
		"paddleocr_vl_markdown_ignore_labels":  " footnote, aside_text ,, ",
		"paddleocr_vl_repetition_penalty":      "1.1",
	})
	if !configured.useOcrForImageBlock {
		t.Fatal("useOcrForImageBlock should be true")
	}
	if !reflect.DeepEqual(configured.markdownIgnoreLabels, []string{"footnote", "aside_text"}) {
		t.Fatalf("markdownIgnoreLabels = %v", configured.markdownIgnoreLabels)
	}
	if configured.repetitionPenalty != 1.1 {
		t.Fatalf("repetitionPenalty = %v", configured.repetitionPenalty)
	}

	defaults := NewPaddleOCRVLReader(nil)
	if defaults.useOcrForImageBlock || defaults.markdownIgnoreLabels != nil || defaults.repetitionPenalty != 0 {
		t.Fatalf("defaults changed: %+v", defaults)
	}

	cleared := NewPaddleOCRVLReader(map[string]string{
		"paddleocr_vl_markdown_ignore_labels": "",
	})
	if cleared.markdownIgnoreLabels == nil || len(cleared.markdownIgnoreLabels) != 0 {
		t.Fatalf("empty label list must be explicit empty, got %#v", cleared.markdownIgnoreLabels)
	}
	for _, value := range []string{"", "0", "-1", "not-a-number", "NaN", "+Inf"} {
		reader := NewPaddleOCRVLReader(map[string]string{"paddleocr_vl_repetition_penalty": value})
		if reader.repetitionPenalty != 0 {
			t.Fatalf("invalid repetition penalty %q accepted as %v", value, reader.repetitionPenalty)
		}
	}
}

func TestPaddleOCRVLRecognitionPayloadOverrides(t *testing.T) {
	utils.SetSSRFWhitelistFromRaw("127.0.0.1,localhost")
	t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })

	for _, tc := range []struct {
		name        string
		overrides   map[string]string
		wantUseOCR  bool
		wantLabels  []any
		wantPenalty float64
	}{
		{
			name:        "defaults",
			wantUseOCR:  false,
			wantLabels:  []any{"header", "header_image", "footer", "footer_image", "number", "footnote", "aside_text"},
			wantPenalty: 1,
		},
		{
			name: "configured",
			overrides: map[string]string{
				"paddleocr_vl_use_ocr_for_image_block": "true",
				"paddleocr_vl_markdown_ignore_labels":  "footnote,aside_text",
				"paddleocr_vl_repetition_penalty":      "1.1",
			},
			wantUseOCR:  true,
			wantLabels:  []any{"footnote", "aside_text"},
			wantPenalty: 1.1,
		},
		{
			name: "cleared labels",
			overrides: map[string]string{
				"paddleocr_vl_markdown_ignore_labels": "",
			},
			wantUseOCR:  false,
			wantLabels:  []any{},
			wantPenalty: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payloads := make(chan map[string]any, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("decode payload: %v", err)
				}
				payloads <- payload
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"errorCode":0,"result":{"layoutParsingResults":[]}}`)
			}))
			defer server.Close()

			overrides := map[string]string{"paddleocr_vl_endpoint": server.URL}
			for k, v := range tc.overrides {
				overrides[k] = v
			}
			reader := NewPaddleOCRVLReader(overrides)
			if _, _, _, err := reader.callLayoutParsing(
				context.Background(),
				&types.ReadRequest{FileName: "test.pdf", FileType: "pdf"},
				[]byte("test"),
			); err != nil {
				t.Fatalf("callLayoutParsing: %v", err)
			}
			payload := <-payloads
			if got, ok := payload["useOcrForImageBlock"].(bool); !ok || got != tc.wantUseOCR {
				t.Fatalf("useOcrForImageBlock = %v, want %v", payload["useOcrForImageBlock"], tc.wantUseOCR)
			}
			if !reflect.DeepEqual(payload["markdownIgnoreLabels"], tc.wantLabels) {
				t.Fatalf("markdownIgnoreLabels = %#v, want %#v", payload["markdownIgnoreLabels"], tc.wantLabels)
			}
			if got, ok := payload["repetitionPenalty"].(float64); !ok || got != tc.wantPenalty {
				t.Fatalf("repetitionPenalty = %v, want %v", payload["repetitionPenalty"], tc.wantPenalty)
			}
		})
	}
}

func TestPaddleOCRVLReadTimeout(t *testing.T) {
	// Earlier parser tests may have initialized the runtime whitelist.
	utils.SetSSRFWhitelistFromRaw("127.0.0.1,localhost")
	t.Cleanup(func() { utils.SetSSRFWhitelistFromRaw("") })
	for _, mode := range []string{"success", "http timeout", "parent deadline", "parent cancellation"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("SSRF_WHITELIST", "127.0.0.1,localhost")
			t.Setenv("WEKNORA_PADDLEOCR_VL_TIMEOUT", "10s")
			if mode == "http timeout" {
				t.Setenv("WEKNORA_PADDLEOCR_VL_TIMEOUT", "100ms")
			}
			arrived := make(chan struct{})
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				close(arrived)
				if mode == "success" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"errorCode":0,"result":{"layoutParsingResults":[
 {"markdown":{"text":"parsed document","images":{}}}]}}`)
					return
				}
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			defer server.Close()
			defer close(release)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if mode == "parent deadline" {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 100*time.Millisecond)
				defer stop()
			}
			if mode == "parent cancellation" {
				go func() {
					select {
					case <-arrived:
						cancel()
					case <-ctx.Done():
					}
				}()
			}
			reader := NewPaddleOCRVLReader(map[string]string{"paddleocr_vl_endpoint": server.URL})
			result, err := reader.Read(ctx, &types.ReadRequest{
				FileName: "test.pdf", FileType: "pdf", FileContent: []byte("test"),
			})
			if mode == "success" {
				if err != nil {
					t.Fatal(err)
				}
				if result.MarkdownContent != "parsed document" {
					t.Fatalf("unexpected result: %+v", result)
				}
				return
			}
			want := context.DeadlineExceeded
			if mode == "parent cancellation" {
				want = context.Canceled
			}
			if !errors.Is(err, want) {
				t.Fatalf("error = %v, want %v", err, want)
			}
			if mode == "http timeout" && ctx.Err() != nil {
				t.Fatalf("request only stopped at parent deadline: %v", ctx.Err())
			}
		})
	}
}
