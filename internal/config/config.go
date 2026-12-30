// Package config reads the service configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// maxPayload is the largest text a Meshtastic packet carries, in bytes.
const maxPayload = 233

// Config holds everything the service needs to start.
type Config struct {
	// DBPath is the SQLite file holding all persistent state.
	DBPath string
	// Contact is the address sent in the User-Agent, as MET and Politiloggen ask for.
	Contact string
	// County is the county number used to filter sources (50 = Trøndelag).
	County string
	// DryRun logs what would be sent instead of transmitting.
	DryRun bool
	// Sources lists the enabled source names; empty means all.
	Sources []string
	// Location is the time zone used when writing times.
	Location *time.Location

	// NodeAddr is the Meshtastic node's host:port.
	NodeAddr string
	// Channel is the name of the channel to send on; it must exist on the node.
	Channel string
	// HopLimit is how many times a message may be relayed.
	HopLimit uint32

	// MaxBytes is the largest message, in bytes of UTF-8.
	MaxBytes int
	// MinGap is the shortest time between two transmissions.
	MinGap time.Duration
	// DigestEvery is how often batched items are sent.
	DigestEvery time.Duration

	// AI configures the optional language-model step; URL empty means off.
	AI AI
}

// AI is the configuration of the optional language-model step.
type AI struct {
	// URL is the base of an OpenAI-compatible API, e.g. http://host:8080/v1.
	URL string
	// Model is the model name to request.
	Model string
	// Token is sent as a Bearer token. It is never logged.
	Token string
	// Timeout bounds one request.
	Timeout time.Duration
}

// Load reads and validates the configuration.
func Load() (Config, error) {
	c := Config{
		DBPath:   env("MESHALERTS_DB", "meshalerts.db"),
		Contact:  env("MESHALERTS_CONTACT", ""),
		County:   env("MESHALERTS_COUNTY", "50"),
		NodeAddr: env("MESHALERTS_NODE_ADDR", ""),
		Channel:  env("MESHALERTS_CHANNEL", ""),
		AI: AI{
			URL:   strings.TrimRight(env("MESHALERTS_AI_URL", ""), "/"),
			Model: env("MESHALERTS_AI_MODEL", ""),
		},
	}
	var errs []error
	fail := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}

	var err error
	c.DryRun, err = boolean("MESHALERTS_DRY_RUN", true)
	fail(err)
	hops, err := integer("MESHALERTS_HOP_LIMIT", 3, 0, 7)
	fail(err)
	c.HopLimit = uint32(hops) //nolint:gosec // range checked above
	c.MaxBytes, err = integer("MESHALERTS_MAX_BYTES", 200, 40, maxPayload)
	fail(err)
	c.MinGap, err = duration("MESHALERTS_MIN_GAP", 30*time.Second, time.Second)
	fail(err)
	c.DigestEvery, err = duration("MESHALERTS_DIGEST_EVERY", 5*time.Minute, time.Minute)
	fail(err)
	c.AI.Timeout, err = duration("MESHALERTS_AI_TIMEOUT", 60*time.Second, time.Second)
	fail(err)
	c.Location, err = time.LoadLocation(env("MESHALERTS_TZ", "Europe/Oslo"))
	fail(err)
	c.AI.Token, err = secret("MESHALERTS_AI_TOKEN")
	fail(err)

	for _, s := range strings.Split(os.Getenv("MESHALERTS_SOURCES"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			c.Sources = append(c.Sources, s)
		}
	}

	if c.Contact == "" {
		fail(errors.New("MESHALERTS_CONTACT is required: the data providers ask for a contact address in the User-Agent"))
	}
	if strings.ContainsAny(c.Contact, "\r\n") {
		fail(errors.New("MESHALERTS_CONTACT must be a single line"))
	}
	if c.NodeAddr != "" {
		if _, _, err := net.SplitHostPort(c.NodeAddr); err != nil {
			c.NodeAddr = net.JoinHostPort(c.NodeAddr, "4403")
		}
	}
	if !c.DryRun {
		if c.NodeAddr == "" {
			fail(errors.New("MESHALERTS_NODE_ADDR is required unless MESHALERTS_DRY_RUN is true"))
		}
		if c.Channel == "" {
			fail(errors.New("MESHALERTS_CHANNEL is required unless MESHALERTS_DRY_RUN is true"))
		}
	}
	if c.AI.URL != "" && c.AI.Model == "" {
		fail(errors.New("MESHALERTS_AI_MODEL is required when MESHALERTS_AI_URL is set"))
	}
	return c, errors.Join(errs...)
}

// Enabled reports whether the named source should run.
func (c Config) Enabled(name string) bool {
	if len(c.Sources) == 0 {
		return true
	}
	for _, s := range c.Sources {
		if s == name {
			return true
		}
	}
	return false
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func boolean(key string, def bool) (bool, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def, fmt.Errorf("%s: %q is not true or false", key, v)
	}
	return b, nil
}

func integer(key string, def, lo, hi int) (int, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return def, fmt.Errorf("%s: %q is not a number from %d to %d", key, v, lo, hi)
	}
	return n, nil
}

func duration(key string, def, lo time.Duration) (time.Duration, error) {
	v := env(key, "")
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < lo {
		return def, fmt.Errorf("%s: %q is not a duration of at least %s (examples: 30s, 5m, 1h)", key, v, lo)
	}
	return d, nil
}

// secret reads a value from KEY, or from the file named by KEY_FILE, so a
// token can be supplied as a mounted secret instead of in the environment.
func secret(key string) (string, error) {
	if v := env(key, ""); v != "" {
		return v, nil
	}
	path := env(key+"_FILE", "")
	if path == "" {
		return "", nil
	}
	b, err := os.ReadFile(path) //nolint:gosec // the operator chooses the path
	if err != nil {
		return "", fmt.Errorf("%s_FILE: %w", key, err)
	}
	return strings.TrimSpace(string(b)), nil
}
