package file

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestResourceGrantTTLReadsEnvironment(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want time.Duration
	}{
		{name: "unset", raw: "", want: DefaultResourceGrantTTL},
		{name: "whitespace", raw: "   ", want: DefaultResourceGrantTTL},
		{name: "configured hours", raw: "168h", want: 168 * time.Hour},
		{name: "trimmed minutes", raw: " 45m ", want: 45 * time.Minute},
		{name: "invalid duration", raw: "not-a-duration", want: DefaultResourceGrantTTL},
		{name: "zero", raw: "0s", want: DefaultResourceGrantTTL},
		{name: "negative", raw: "-1h", want: DefaultResourceGrantTTL},
		{name: "bare number", raw: "3600", want: DefaultResourceGrantTTL},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("WEKNORA_RESOURCE_GRANT_TTL", tc.raw)
			require.Equal(t, tc.want, ResourceGrantTTL())
		})
	}
}
