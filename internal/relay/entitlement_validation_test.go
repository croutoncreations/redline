package relay

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Each case changes one thing about a valid entitlement, so that only the check
// it names can reject it.
func TestEntitlementValidationRejectsIncoherentEntitlements(t *testing.T) {
	receivedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	exp := receivedAt.Add(EntitlementLifetime).Unix()
	sid := SessionSID("session-validation-123456")
	otherSID := SessionSID("another-session-123456789")

	claims := fmt.Sprintf(`{"exp":%d,"sid":%q,"max_clients":5}`, exp, sid)
	signature := base64.StdEncoding.EncodeToString(make([]byte, 64))
	tokenFor := func(claims, signature string) Secret {
		return NewSecret(base64.StdEncoding.EncodeToString([]byte(claims)) + "." + signature)
	}
	// The token and the issuer response agree on max_clients, so only the
	// allowed range is at issue.
	withClients := func(n int) func(*Entitlement) {
		return func(e *Entitlement) {
			e.MaxClients = n
			e.Token = NewSecret(testEntitlementToken(t, exp, sid, n))
		}
	}
	withSeats := func(seats, used int) func(*Entitlement) {
		return func(e *Entitlement) { e.Seats, e.SeatsUsed = seats, used }
	}
	withToken := func(token Secret) func(*Entitlement) {
		return func(e *Entitlement) { e.Token = token }
	}

	const (
		outOfRange   = "values are out of range"
		disagree     = "token and issuer response disagree"
		badClaims    = "token claims are invalid"
		badFormat    = "token format is invalid"
		badSignature = "token signature is malformed"
	)
	for _, tc := range []struct {
		name    string
		sid     string // defaults to sid
		change  func(*Entitlement)
		wantErr string // empty means accepted
	}{
		{name: "baseline", change: func(*Entitlement) {}},
		{name: "unpadded base64", change: withToken(NewSecret(
			base64.RawStdEncoding.EncodeToString([]byte(claims)) + "." + base64.RawStdEncoding.EncodeToString(make([]byte, 64))))},

		{name: "one client", change: withClients(1)},
		{name: "most clients", change: withClients(25)},
		{name: "no clients", change: withClients(0), wantErr: outOfRange},
		{name: "too many clients", change: withClients(26), wantErr: outOfRange},
		{name: "most seats all used", change: withSeats(10000, 10000)},
		{name: "no seats", change: withSeats(0, 1), wantErr: outOfRange},
		{name: "too many seats", change: withSeats(10001, 1), wantErr: outOfRange},
		{name: "no seat used", change: withSeats(1, 0), wantErr: outOfRange},
		{name: "more seats used than owned", change: withSeats(1, 2), wantErr: outOfRange},

		{name: "token for another session", change: withToken(NewSecret(testEntitlementToken(t, exp, otherSID, 5))), wantErr: disagree},
		{name: "token grants more clients than the response", change: withToken(NewSecret(testEntitlementToken(t, exp, sid, 25))), wantErr: disagree},
		{name: "token grants fewer clients than the response", change: withToken(NewSecret(testEntitlementToken(t, exp, sid, 1))), wantErr: disagree},

		{name: "malformed sid", sid: "not-a-session-digest", change: withToken(NewSecret(testEntitlementToken(t, exp, "not-a-session-digest", 5))), wantErr: "sid is malformed"},
		{name: "no token", change: withToken(NewSecret("")), wantErr: "token is missing or too large"},
		// Trailing spaces keep the claims valid, leaving size as the only fault.
		{name: "oversized token", change: withToken(tokenFor(claims+strings.Repeat(" ", maxEntitlementToken), signature)), wantErr: "token is missing or too large"},
		{name: "no signature part", change: withToken(NewSecret(base64.StdEncoding.EncodeToString([]byte(claims)))), wantErr: badFormat},
		{name: "empty signature", change: withToken(tokenFor(claims, "")), wantErr: badFormat},
		{name: "extra token part", change: withToken(tokenFor(claims, signature+".extra")), wantErr: badFormat},
		{name: "signature not base64", change: withToken(tokenFor(claims, "!!!!")), wantErr: badSignature},
		{name: "short signature", change: withToken(tokenFor(claims, base64.StdEncoding.EncodeToString(make([]byte, 63)))), wantErr: badSignature},
		{name: "long signature", change: withToken(tokenFor(claims, base64.StdEncoding.EncodeToString(make([]byte, 65)))), wantErr: badSignature},
		{name: "claims not base64", change: withToken(NewSecret("!!!!." + signature)), wantErr: "token claims encoding is invalid"},
		{name: "claims not JSON", change: withToken(tokenFor("claims", signature)), wantErr: badClaims},
		{name: "unknown claim", change: withToken(tokenFor(strings.TrimSuffix(claims, "}")+`,"admin":true}`, signature)), wantErr: badClaims},
		{name: "data after claims", change: withToken(tokenFor(claims+claims, signature)), wantErr: badClaims},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entitlement := Entitlement{Token: tokenFor(claims, signature), Exp: exp, MaxClients: 5, Seats: 2, SeatsUsed: 1}
			tc.change(&entitlement)
			sessionSID := tc.sid
			if sessionSID == "" {
				sessionSID = sid
			}
			err := ValidateEntitlementAt(entitlement, sessionSID, receivedAt)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("valid entitlement rejected: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validation error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

// The cache file repeats the token's claims beside it. A file whose two copies
// disagree must not be published.
func TestEntitlementCacheRejectsRecordsThatDisagreeWithTheirToken(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	exp := now.Add(time.Hour).Unix()
	sid := SessionSID("session-cached-claims-123456")
	otherSID := SessionSID("another-cached-session-123456")
	fingerprint := CredentialFingerprint("cached-claims-license")

	for _, tc := range []struct {
		name   string
		change func(*CachedEntitlement)
		ok     bool
	}{
		{name: "unchanged", change: func(*CachedEntitlement) {}, ok: true},
		{name: "expiry extended", change: func(c *CachedEntitlement) { c.Exp += 3600 }},
		{name: "client limit raised", change: func(c *CachedEntitlement) { c.MaxClients = 25 }},
		{name: "token from another session", change: func(c *CachedEntitlement) {
			c.Token = NewSecret(testEntitlementToken(t, exp, otherSID, 5))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cached := CachedEntitlement{
				SchemaVersion: EntitlementCacheSchemaVersion, CredentialFingerprint: fingerprint,
				Token: NewSecret(testEntitlementToken(t, exp, sid, 5)), Exp: exp,
				ObtainedAt: now.Unix(), SID: sid, MaxClients: 5,
			}
			tc.change(&cached)
			// Written directly, as something other than Save would leave it.
			raw, err := json.Marshal(cached)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "relay-entitlement.json")
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			loaded, valid, err := NewEntitlementCacheStore(path).Load(sid, fingerprint, now)
			if tc.ok {
				if err != nil || !valid || loaded.Token.Value() != cached.Token.Value() {
					t.Fatalf("coherent cache rejected: valid=%v err=%v", valid, err)
				}
				return
			}
			if err == nil || valid || loaded.Token.Value() != "" {
				t.Fatalf("incoherent cache published: valid=%v err=%v", valid, err)
			}
		})
	}
}
