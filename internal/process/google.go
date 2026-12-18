package process

import "slices"

// googleCredentialVariables switch Google's CLIs from the signed-in plan to
// API-key (or Vertex) billing. None may reach the Antigravity CLI: Redline
// meters and schedules the plan's quota, and a key elsewhere on the machine
// must not quietly move runs onto another bill.
var googleCredentialVariables = []string{
	"GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_GENAI_USE_VERTEXAI",
	"GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION",
}

// WithoutGoogleCredentials returns environment without the Google
// credential variables. Used for every agy invocation: usage reads and runs.
//
// Names match exactly on every platform, unlike WithoutVariables.
func WithoutGoogleCredentials(environment []string) []string {
	return withoutMatching(environment, func(name string) bool {
		return slices.Contains(googleCredentialVariables, name)
	})
}
