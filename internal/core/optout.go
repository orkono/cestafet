package core

import (
	"os"
	"strings"
)

// DisabledEnv is the environment variable that keeps one Claude Code session
// out of cestafet, e.g. a short-lived read-only helper started with `claude -p`.
const DisabledEnv = "CESTAFET_DISABLED"

// DisabledMessage is what every MCP tool answers in a disabled session.
const DisabledMessage = "cestafet is disabled for this session (" + DisabledEnv + " is set): it is not " +
	"registered with the project and receives no notices; nothing to do here"

// Disabled reports whether this process runs for a session that opted out:
// CESTAFET_DISABLED is 1 or true (any case). Any other value, or none, leaves
// cestafet enabled, so a launcher can pass CESTAFET_DISABLED=0 to a child or
// remove the variable (env -u CESTAFET_DISABLED) to keep it enabled.
func Disabled() bool { return DisabledValue(os.Getenv(DisabledEnv)) }

// DisabledValue reports whether a value of CESTAFET_DISABLED opts out.
func DisabledValue(v string) bool {
	v = strings.TrimSpace(v)
	return v == "1" || strings.EqualFold(v, "true")
}
