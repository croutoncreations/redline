package process

import "runtime"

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
// Names match like WithoutVariables: ignoring case on Windows, where a
// mixed-case Gemini_Api_Key is the same variable the CLI reads.
func WithoutGoogleCredentials(environment []string) []string {
	return withoutGoogleCredentials(runtime.GOOS, environment)
}

func withoutGoogleCredentials(goos string, environment []string) []string {
	return WithoutVariables(goos, environment, googleCredentialVariables...)
}
