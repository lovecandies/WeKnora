package cmdutil

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNormalizeHost(t *testing.T) {
	cases := []struct {
		name    string
		host    string
		want    string
		wantErr bool
	}{
		{"origin", "https://kb.example.com", "https://kb.example.com", false},
		{"trailing slash trimmed", "https://kb.example.com/", "https://kb.example.com", false},
		{"deployment subpath", "https://corp.example.com/weknora", "https://corp.example.com/weknora", false},
		{
			"nested API base path", "https://kb.example.com/weknora/api/v1",
			"", true,
		},
		{"nested API base trailing slash", "https://kb.example.com/weknora/API/v1/", "", true},
		{"path that merely starts with api", "https://kb.example.com/api/v10", "https://kb.example.com/api/v10", false},
		{"api base path", "https://kb.example.com/api/v1", "", true},
		{"api base path with trailing slash", "https://kb.example.com/api/v1/", "", true},
		{"api base path with port", "http://127.0.0.1:8080/api/v1", "", true},
		{"empty", "  ", "", true},
		{"wrong scheme", "ftp://kb.example.com", "", true},
		{"no host", "https://", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeHost(tc.host)
			if tc.wantErr {
				var typed *Error
				if !errors.As(err, &typed) || typed.Code != CodeInputInvalidArgument {
					t.Fatalf("want *Error CodeInputInvalidArgument, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNormalizeHost_APIBaseHint(t *testing.T) {
	_, err := NormalizeHost("https://kb.example.com/api/v1")
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("want *Error, got %v", err)
	}
	if !strings.Contains(typed.Hint, "origin") || !strings.Contains(typed.Hint, "/api/v1") {
		t.Fatalf("hint does not explain the fix: %q", typed.Hint)
	}
}

func TestValidateHTTPURLNamesRejectedValue(t *testing.T) {
	cases := []struct {
		name      string
		value     string
		wantInMsg string
	}{
		{"missing scheme", "kb.example.com", `"kb.example.com"`},
		{"wrong scheme", "ftp://kb.example.com", `"ftp://kb.example.com"`},
		{"missing host", "https://", `"https://"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateHTTPURL("--host", tc.value)
			require.Error(t, err)
			var typed *Error
			require.ErrorAs(t, err, &typed)
			require.Equal(t, CodeInputInvalidArgument, typed.Code)
			require.Contains(t, typed.Message, tc.wantInMsg)
			require.NotContains(t, typed.Message, `got ""`)
		})
	}
}

func TestValidateHTTPURLSchemeHintIsGeneric(t *testing.T) {
	err := ValidateHTTPURL("<url>", "not-a-url")
	var typed *Error
	require.ErrorAs(t, err, &typed)
	require.Contains(t, typed.Message, `"not-a-url"`)
	require.Contains(t, typed.Hint, "https://example.com")
	require.NotContains(t, typed.Hint, "kb.example.com")
}

func TestValidateHTTPURLAcceptsHTTPAndHTTPS(t *testing.T) {
	for _, value := range []string{"http://kb.example.com", "https://kb.example.com:8080/base"} {
		require.NoError(t, ValidateHTTPURL("--host", value))
	}
}

func TestNormalizeHostQuotesTypedValue(t *testing.T) {
	for _, value := range []string{"https://", "kb.example.com"} {
		_, err := NormalizeHost(value)
		require.Error(t, err)
		var typed *Error
		require.ErrorAs(t, err, &typed)
		require.Contains(t, typed.Message, `"`+value+`"`)
	}
}
