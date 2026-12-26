package file

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
)

const (
	// DefaultResourceGrantTTL is the lifetime of a resource access grant
	// when WEKNORA_RESOURCE_GRANT_TTL is unset or invalid.
	DefaultResourceGrantTTL = 2 * time.Hour

	resourceGrantTTLEnvVar = "WEKNORA_RESOURCE_GRANT_TTL"
)

var (
	invalidResourceGrantTTLMu      sync.Mutex
	lastInvalidResourceGrantTTLKey string
)

// ResourceGrantTTL resolves the lifetime for newly issued resource grants
// (/r/<token>) from WEKNORA_RESOURCE_GRANT_TTL. The value must be a positive
// Go duration such as 168h. Existing grants keep the expiry they were created
// with; changing the environment variable only affects newly issued grants.
func ResourceGrantTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv(resourceGrantTTLEnvVar))
	if raw == "" {
		return DefaultResourceGrantTTL
	}
	ttl, err := time.ParseDuration(raw)
	if err != nil || ttl <= 0 {
		reason := "duration must be greater than zero"
		if err != nil {
			reason = err.Error()
		}
		logInvalidResourceGrantTTL(raw, reason)
		return DefaultResourceGrantTTL
	}
	return ttl
}

func logInvalidResourceGrantTTL(raw, reason string) {
	key := raw + "\x00" + reason
	invalidResourceGrantTTLMu.Lock()
	if key == lastInvalidResourceGrantTTLKey {
		invalidResourceGrantTTLMu.Unlock()
		return
	}
	lastInvalidResourceGrantTTLKey = key
	invalidResourceGrantTTLMu.Unlock()

	logger.Warnf(context.Background(),
		"[Resource] ignoring invalid %s=%q (%s); expected a positive Go duration such as 168h; using default %s",
		resourceGrantTTLEnvVar, raw, reason, DefaultResourceGrantTTL)
}
