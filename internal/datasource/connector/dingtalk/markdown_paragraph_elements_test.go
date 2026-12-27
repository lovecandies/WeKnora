package dingtalk

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRenderParagraphReadsLiveElementImages(t *testing.T) {
	result := renderDocument("测试文档", []json.RawMessage{
		rawJSON(`{"blockType":"paragraph","index":0,"id":"p1","paragraph":{` +
			`"text":"架构图说明",` +
			`"elements":[` +
			`{"elementType":"text","text":{"text":"架构图说明","style":{"bold":true}}},` +
			`{"elementType":"image","image":{"src":"https://alidocs.oss-cn-zhangjiakou.aliyuncs.com/img/arch.png"}},` +
			`{"elementType":"image","image":{"src":"/core/api/resources/img/5eecdaf4"}}` +
			`]}}`),
	})

	want := "# 测试文档\n\n架构图说明\n![image](https://alidocs.oss-cn-zhangjiakou.aliyuncs.com/img/arch.png)\n"
	if result.Markdown != want {
		t.Fatalf("Markdown = %q, want %q", result.Markdown, want)
	}
	if result.UnresolvedImages != 1 {
		t.Fatalf("UnresolvedImages = %d, want 1", result.UnresolvedImages)
	}
	if len(result.UnknownTypes) != 0 {
		t.Fatalf("UnknownTypes = %#v, want none", result.UnknownTypes)
	}
	if strings.Contains(result.Markdown, "/core/api/resources") {
		t.Fatalf("internal image path rendered into Markdown:\n%s", result.Markdown)
	}
}

func TestRenderParagraphElementImageWithoutText(t *testing.T) {
	result := renderDocument("", []json.RawMessage{
		rawJSON(`{"blockType":"paragraph","paragraph":{"text":"","elements":[` +
			`{"elementType":"image","image":{"src":"https://example.com/a.png"}}]}}`),
	})

	want := "![image](https://example.com/a.png)\n"
	if result.Markdown != want {
		t.Fatalf("Markdown = %q, want %q", result.Markdown, want)
	}
	if result.UnresolvedImages != 0 {
		t.Fatalf("UnresolvedImages = %d, want 0", result.UnresolvedImages)
	}
}

func TestRenderParagraphUnresolvedElementImagesStayOutOfMarkdown(t *testing.T) {
	result := renderDocument("", []json.RawMessage{
		rawJSON(`{"blockType":"paragraph","paragraph":{"text":"","elements":[` +
			`{"elementType":"image","image":{"src":"/core/api/resources/img/abc"}},` +
			`{"elementType":"image","image":{"src":"javascript:alert(1)"}}]}}`),
	})

	if result.Markdown != "" {
		t.Fatalf("Markdown = %q, want empty", result.Markdown)
	}
	if result.UnresolvedImages != 2 {
		t.Fatalf("UnresolvedImages = %d, want 2", result.UnresolvedImages)
	}
	if len(result.UnknownTypes) != 0 {
		t.Fatalf("UnknownTypes = %#v, want none", result.UnknownTypes)
	}
}
