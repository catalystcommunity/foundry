package contour

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// TimeoutInfinity disables an Envoy timeout in a ContourConfiguration.
const TimeoutInfinity = "infinity"

// DefaultEnvoyIdleTimeout is the Foundry default for the connection and
// stream idle timeouts. Envoy defaults are 60s and 5m.
const DefaultEnvoyIdleTimeout = "300s"

// envoyTimeoutField maps one stack config key to its ContourConfiguration
// field and to its location in ContourEnvoyTimeouts.
type envoyTimeoutField struct {
	key   string
	field string
	ptr   func(*ContourEnvoyTimeouts) **string
}

// envoyTimeoutFields lists the timeouts in manifest order.
var envoyTimeoutFields = []envoyTimeoutField{
	{"request", "requestTimeout", func(t *ContourEnvoyTimeouts) **string { return &t.Request }},
	{"connection_idle", "connectionIdleTimeout", func(t *ContourEnvoyTimeouts) **string { return &t.ConnectionIdle }},
	{"stream_idle", "streamIdleTimeout", func(t *ContourEnvoyTimeouts) **string { return &t.StreamIdle }},
	{"max_connection_duration", "maxConnectionDuration", func(t *ContourEnvoyTimeouts) **string { return &t.MaxConnectionDuration }},
	{"delayed_close", "delayedCloseTimeout", func(t *ContourEnvoyTimeouts) **string { return &t.DelayedClose }},
	{"connection_shutdown_grace_period", "connectionShutdownGracePeriod", func(t *ContourEnvoyTimeouts) **string { return &t.ConnectionShutdownGracePeriod }},
	{"connect", "connectTimeout", func(t *ContourEnvoyTimeouts) **string { return &t.Connect }},
}

// DefaultEnvoyTimeouts returns the Foundry default Envoy timeouts.
func DefaultEnvoyTimeouts() *ContourEnvoyTimeouts {
	connectionIdle := DefaultEnvoyIdleTimeout
	streamIdle := DefaultEnvoyIdleTimeout
	return &ContourEnvoyTimeouts{
		ConnectionIdle: &connectionIdle,
		StreamIdle:     &streamIdle,
	}
}

// applyEnvoyTimeouts merges the envoy_timeouts map from the stack config into
// timeouts. A null or empty value removes the field, so Envoy uses its own
// default. An unknown key or a bad duration is an error.
func applyEnvoyTimeouts(timeouts *ContourEnvoyTimeouts, raw interface{}) error {
	m, ok := raw.(map[string]interface{})
	if !ok {
		return fmt.Errorf("envoy_timeouts must be a map")
	}
	fields := make(map[string]envoyTimeoutField, len(envoyTimeoutFields))
	for _, f := range envoyTimeoutFields {
		fields[f.key] = f
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, key := range keys {
		f, known := fields[key]
		if !known {
			return fmt.Errorf("envoy_timeouts.%s: unknown key (valid keys: %s)", key, envoyTimeoutKeys())
		}
		value, set, err := normalizeEnvoyDuration(m[key])
		if err != nil {
			return fmt.Errorf("envoy_timeouts.%s: %w", key, err)
		}
		if !set {
			*f.ptr(timeouts) = nil
			continue
		}
		*f.ptr(timeouts) = &value
	}
	return nil
}

// validateEnvoyTimeouts checks every set timeout. It catches bad values that
// were set in Go code, not only through ParseConfig.
func (c *Config) validateEnvoyTimeouts() error {
	if c.EnvoyTimeouts == nil {
		return nil
	}
	for _, f := range envoyTimeoutFields {
		v := *f.ptr(c.EnvoyTimeouts)
		if v == nil {
			continue
		}
		if _, _, err := normalizeEnvoyDuration(*v); err != nil {
			return fmt.Errorf("envoy_timeouts.%s: %w", f.key, err)
		}
	}
	return nil
}

// normalizeEnvoyDuration converts a stack config value to a Contour duration.
// It accepts a number of seconds, a Go duration string, or "infinity". Zero
// means "infinity". The second result is false when the value is null or empty.
func normalizeEnvoyDuration(raw interface{}) (string, bool, error) {
	switch v := raw.(type) {
	case nil:
		return "", false, nil
	case int:
		return secondsDuration(float64(v))
	case int64:
		return secondsDuration(float64(v))
	case uint64:
		return secondsDuration(float64(v))
	case float64:
		return secondsDuration(v)
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return "", false, nil
		}
		lower := strings.ToLower(s)
		if lower == TimeoutInfinity || lower == "infinite" {
			return TimeoutInfinity, true, nil
		}
		if n, err := strconv.ParseFloat(s, 64); err == nil {
			return secondsDuration(n)
		}
		d, err := time.ParseDuration(s)
		if err != nil {
			return "", false, fmt.Errorf("invalid duration %q: use seconds (900), a Go duration (300s, 2h, 1h30m) or %q", v, TimeoutInfinity)
		}
		if d < 0 {
			return "", false, fmt.Errorf("invalid duration %q: must not be negative", v)
		}
		if d == 0 {
			return TimeoutInfinity, true, nil
		}
		return s, true, nil
	default:
		return "", false, fmt.Errorf("invalid duration %v: must be a number of seconds or a duration string", raw)
	}
}

// secondsDuration converts a number of seconds to a Contour duration string.
func secondsDuration(seconds float64) (string, bool, error) {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return "", false, fmt.Errorf("invalid duration %v", seconds)
	}
	if seconds < 0 {
		return "", false, fmt.Errorf("invalid duration %v: must not be negative", seconds)
	}
	if seconds == 0 {
		return TimeoutInfinity, true, nil
	}
	if seconds > float64(math.MaxInt64/int64(time.Second)) {
		return "", false, fmt.Errorf("invalid duration %v seconds: too large, use %q for no limit", seconds, TimeoutInfinity)
	}
	return strconv.FormatFloat(seconds, 'f', -1, 64) + "s", true, nil
}

func envoyTimeoutKeys() string {
	keys := make([]string, 0, len(envoyTimeoutFields))
	for _, f := range envoyTimeoutFields {
		keys = append(keys, f.key)
	}
	return strings.Join(keys, ", ")
}

// envoyTimeoutsManifest returns the spec.envoy block of the
// ContourConfiguration, or "" when no timeout is set.
func envoyTimeoutsManifest(timeouts *ContourEnvoyTimeouts) string {
	if timeouts == nil {
		return ""
	}
	var b strings.Builder
	for _, f := range envoyTimeoutFields {
		v := *f.ptr(timeouts)
		if v == nil {
			continue
		}
		fmt.Fprintf(&b, "      %s: %q\n", f.field, *v)
	}
	if b.Len() == 0 {
		return ""
	}
	return "  envoy:\n    timeouts:\n" + b.String()
}
