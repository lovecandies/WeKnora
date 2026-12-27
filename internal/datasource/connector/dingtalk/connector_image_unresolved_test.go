package dingtalk

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
)

func TestFetchAllReportsUnresolvedParagraphImages(t *testing.T) {
	api := &fakeAPI{
		workspaces: []workspace{{ID: "space", RootNodeID: "root", Name: "Space"}},
		nodes: map[string][]node{
			"root": {{
				ID: "doc-images", Type: "FILE", Category: "ALIDOC", Extension: "adoc",
				Name: "Architecture",
			}},
		},
		blocks: map[string][]json.RawMessage{
			"doc-images": {rawJSON(`{"blockType":"paragraph","paragraph":{"text":"架构图说明","elements":[` +
				`{"elementType":"image","image":{"src":"/core/api/resources/img/abc"}}]}}`)},
		},
		nodeErrors:  make(map[string]error),
		blockErrors: make(map[string]error),
	}

	var buf bytes.Buffer
	logger.SetOutput(&buf)
	defer logger.SetOutput(os.Stdout)

	items, err := testConnector(api).FetchAll(context.Background(), testConfig("space"), []string{"space"})
	if err != nil {
		t.Fatalf("FetchAll() error = %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("FetchAll() returned %d items, want 1", len(items))
	}
	if got := items[0].Metadata["image_unresolved"]; got != "1" {
		t.Fatalf("metadata image_unresolved = %q, want %q", got, "1")
	}
	if strings.Contains(string(items[0].Content), "/core/api/resources") {
		t.Fatalf("internal image path leaked into content: %q", string(items[0].Content))
	}
	for _, want := range []string{
		"stage=DingTalkConnector",
		"action=image_unresolved",
		`node_id="doc-images"`,
		"count=1",
	} {
		if !strings.Contains(buf.String(), want) {
			t.Fatalf("pipeline event missing %q:\n%s", want, buf.String())
		}
	}
}

func TestFetchAllRendersPublicParagraphImagesWithoutWarning(t *testing.T) {
	api := &fakeAPI{
		workspaces: []workspace{{ID: "space", RootNodeID: "root", Name: "Space"}},
		nodes: map[string][]node{
			"root": {{
				ID: "doc-public", Type: "FILE", Category: "ALIDOC", Extension: "adoc",
				Name: "Public images",
			}},
		},
		blocks: map[string][]json.RawMessage{
			"doc-public": {rawJSON(`{"blockType":"paragraph","paragraph":{"text":"图文","elements":[` +
				`{"elementType":"image","image":{"src":"https://example.com/a.png"}}]}}`)},
		},
		nodeErrors:  make(map[string]error),
		blockErrors: make(map[string]error),
	}

	var buf bytes.Buffer
	logger.SetOutput(&buf)
	defer logger.SetOutput(os.Stdout)

	items, err := testConnector(api).FetchAll(context.Background(), testConfig("space"), []string{"space"})
	if err != nil {
		t.Fatalf("FetchAll() error = %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("FetchAll() returned %d items, want 1", len(items))
	}
	if !strings.Contains(string(items[0].Content), "![image](https://example.com/a.png)") {
		t.Fatalf("public image missing from content: %q", string(items[0].Content))
	}
	if _, exists := items[0].Metadata["image_unresolved"]; exists {
		t.Fatalf("metadata = %#v, want no image_unresolved", items[0].Metadata)
	}
	if strings.Contains(buf.String(), "action=image_unresolved") {
		t.Fatalf("unexpected image warning:\n%s", buf.String())
	}
}
