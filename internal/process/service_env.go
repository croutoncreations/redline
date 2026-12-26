package process

import (
	"os"
	"runtime"
	"slices"
	"strings"
)

// serviceOnlyVariables are never passed to anything Redline starts. The
// platform session key carries full dashboard access; the run markers are
// Redline's to set per run, so an inherited copy must never mislabel one.
var serviceOnlyVariables = []string{"REDLINE_OPENAI_SESSION_KEY", "REDLINE_OPENAI_API_CREDITS",
	"REDLINE_ANTHROPIC_API_CREDITS", "REDLINE_PROVIDER_ACCOUNT_ID"}

// gitRepositoryVariables override a command's working directory and point Git
// at another repository or index. A service started from a Git hook or agent
// inherits them; passed on, a run's commits would land outside its workspace.
// Other GIT_ variables (SSH command, author identity) are the operator's own.
var gitRepositoryVariables = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR",
	"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY"}

// WithoutServiceOnlyVariables drops the variables only Redline may set from
// environment, ignoring case on Windows.
func WithoutServiceOnlyVariables(environment []string) []string {
	return serviceEnvironment(runtime.GOOS, environment)
}

// ServiceEnvironment is the service's environment for an agent run or a
// workspace hook, without the variables only Redline may set or inherited Git
// repository overrides.
func ServiceEnvironment() []string {
	return serviceEnvironment(runtime.GOOS, os.Environ())
}

func serviceEnvironment(goos string, environment []string) []string {
	environment = WithoutVariables(goos, environment, serviceOnlyVariables...)
	return WithoutVariables(goos, environment, gitRepositoryVariables...)
}

// WithoutVariables drops every entry of environment named in names. Windows
// environment names are case-insensitive, so on goos "windows" a mixed-case
// entry such as OpenAI_Base_URL matches OPENAI_BASE_URL; elsewhere names
// match exactly.
func WithoutVariables(goos string, environment []string, names ...string) []string {
	return withoutMatching(environment, func(name string) bool {
		return slices.ContainsFunc(names, func(drop string) bool {
			if goos == "windows" {
				return strings.EqualFold(name, drop)
			}
			return name == drop
		})
	})
}

// WithoutPrefixes drops every entry of environment whose name starts with
// one of prefixes, ignoring case on goos "windows" as WithoutVariables does.
func WithoutPrefixes(goos string, environment []string, prefixes ...string) []string {
	return withoutMatching(environment, func(name string) bool {
		return slices.ContainsFunc(prefixes, func(prefix string) bool {
			if goos == "windows" {
				return len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix)
			}
			return strings.HasPrefix(name, prefix)
		})
	})
}

func withoutMatching(environment []string, drop func(name string) bool) []string {
	kept := make([]string, 0, len(environment))
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if !drop(name) {
			kept = append(kept, entry)
		}
	}
	return kept
}
