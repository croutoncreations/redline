package nativeusage

import (
	"encoding/base64"
	"testing"
)

func TestJWTExpiryAcceptsNonIntegerNumericDate(t *testing.T) {
	// RFC 7519 NumericDate may carry a fractional part or exponent notation.
	for _, exp := range []string{`1700000000`, `1700000000.5`, `1.7e9`} {
		payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":` + exp + `}`))
		got, ok := jwtExpiry("h." + payload + ".s")
		if !ok {
			t.Fatalf("exp %s: not parsed", exp)
		}
		if got.Unix() != 1700000000 {
			t.Fatalf("exp %s: got %v", exp, got.Unix())
		}
	}
}
