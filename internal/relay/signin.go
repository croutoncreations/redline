package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
)

// Sign in on this Mac: the issuer's device authorization flow. The service asks
// the issuer for a short user code, the person approves it in a browser signed
// in to their account, and the service polls until the issuer hands over this
// Mac's credential (the same secret the license-key path stores in Keychain).
// The device code and the credential never leave the service.

var (
	ErrSignInPending  = errors.New("sign-in is waiting for approval in the browser")
	ErrSignInSlowDown = errors.New("sign-in polled too quickly")
	ErrSignInDenied   = errors.New("sign-in was cancelled in the browser")
	ErrSignInExpired  = errors.New("sign-in code expired")
)

var signInUserCode = regexp.MustCompile(`^[A-Z]{4}-[A-Z]{4}$`)

type SignInStart struct {
	DeviceCode      Secret
	UserCode        string
	VerificationURL string
	ExpiresIn       int
	Interval        int
}

type SignInResult struct {
	LicenseKey Secret
	Email      string
	Seats      int
}

func (c *IssuerClient) StartSignIn(ctx context.Context, label string) (SignInStart, error) {
	if !validLabel(label) {
		return SignInStart{}, &IssuerError{Kind: IssuerInvalidResponse, cause: errors.New("label is invalid")}
	}
	body, _ := json.Marshal(map[string]string{"label": label})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("v1", "device"), bytes.NewReader(body))
	if err != nil {
		return SignInStart{}, &IssuerError{Kind: IssuerInvalidResponse, cause: err}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, raw, err := c.do(req)
	if err != nil {
		return SignInStart{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return SignInStart{}, classifyStatus(resp.StatusCode)
	}
	var result struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
	}
	if err := decodeStrict(raw, &result); err != nil {
		return SignInStart{}, &IssuerError{Kind: IssuerInvalidResponse, Status: resp.StatusCode, cause: err}
	}
	verification, err := safeHTTPSURL(result.VerificationURIComplete)
	// The page the person opens must be the issuer's own: a response cannot
	// send them to sign in somewhere else.
	if err != nil || originOf(verification) != originOf(c.base) || verification.Fragment != "" {
		return SignInStart{}, &IssuerError{Kind: IssuerInvalidResponse, Status: resp.StatusCode, cause: errors.New("verification page is not on the issuer")}
	}
	if result.DeviceCode == "" || len(result.DeviceCode) > 200 || !signInUserCode.MatchString(result.UserCode) ||
		result.ExpiresIn < 30 || result.ExpiresIn > 3600 || result.Interval < 1 || result.Interval > 60 {
		return SignInStart{}, &IssuerError{Kind: IssuerInvalidResponse, Status: resp.StatusCode, cause: errors.New("sign-in response is out of range")}
	}
	return SignInStart{
		DeviceCode: NewSecret(result.DeviceCode), UserCode: result.UserCode, VerificationURL: verification.String(),
		ExpiresIn: result.ExpiresIn, Interval: result.Interval,
	}, nil
}

func (c *IssuerClient) PollSignIn(ctx context.Context, deviceCode Secret) (SignInResult, error) {
	body, _ := json.Marshal(map[string]string{"device_code": deviceCode.Value()})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint("v1", "device", "token"), bytes.NewReader(body))
	if err != nil {
		return SignInResult{}, &IssuerError{Kind: IssuerInvalidResponse, cause: err}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, raw, err := c.do(req)
	if err != nil {
		return SignInResult{}, err
	}
	switch resp.StatusCode {
	case http.StatusOK:
		var result struct {
			LicenseKey string  `json:"license_key"`
			Email      *string `json:"email"`
			Seats      int     `json:"seats"`
		}
		if err := decodeStrict(raw, &result); err != nil || result.LicenseKey == "" || len(result.LicenseKey) > 4096 || result.Seats < 0 || result.Seats > 10000 {
			return SignInResult{}, &IssuerError{Kind: IssuerInvalidResponse, Status: resp.StatusCode, cause: fmt.Errorf("sign-in result is invalid")}
		}
		email := ""
		if result.Email != nil && len(*result.Email) <= 254 && validLabel(*result.Email) {
			email = *result.Email
		}
		return SignInResult{LicenseKey: NewSecret(result.LicenseKey), Email: email, Seats: result.Seats}, nil
	case http.StatusPreconditionRequired:
		return SignInResult{}, ErrSignInPending
	case http.StatusTooManyRequests:
		return SignInResult{}, ErrSignInSlowDown
	case http.StatusForbidden:
		return SignInResult{}, ErrSignInDenied
	case http.StatusGone:
		return SignInResult{}, ErrSignInExpired
	default:
		return SignInResult{}, classifyStatus(resp.StatusCode)
	}
}
