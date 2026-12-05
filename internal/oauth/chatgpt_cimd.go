package oauth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"
)

const (
	chatGPTClientID = "https://chatgpt.com/oauth/client.json"
	chatGPTJWKS = "https://chatgpt.com/oauth/jwks.json"
	chatGPTRedirect = "https://chatgpt.com/connector_platform_oauth_redirect"
	jwtAssertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
)

type chatGPTMetadata struct {
	ClientID string `json:"client_id"`
	RedirectURIs []string `json:"redirect_uris"`
	Methods []string `json:"token_endpoint_auth_methods_supported"`
	PreferredMethod string `json:"token_endpoint_auth_method"`
	JWKSURI string `json:"jwks_uri"`
	SigningAlg string `json:"token_endpoint_auth_signing_alg"`
}

type chatGPTJWK struct {
	KID string `json:"kid"`
	KTY string `json:"kty"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N string `json:"n"`
	E string `json:"e"`
}

type chatGPTKeySet struct {
	Keys []chatGPTJWK `json:"keys"`
}

// Fetch only the exact official provider URLs; do not fetch caller-controlled
// URLs or follow redirects. Network errors fail closed.
func fetchChatGPTJSON(ctx context.Context, endpoint string, out any) error {
	if endpoint != chatGPTClientID && endpoint != chatGPTJWKS {
		return errors.New("unrecognized ChatGPT endpoint")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	h := &http.Client{Timeout: 5*time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := h.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New("ChatGPT public identity endpoint unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return errors.New("invalid ChatGPT identity response")
	}
	return json.Unmarshal(raw, out)
}

func validateChatGPTMetadata(m chatGPTMetadata) error {
	if m.ClientID != chatGPTClientID || m.JWKSURI != chatGPTJWKS || m.SigningAlg != "RS256" ||
		!contains(m.RedirectURIs, chatGPTRedirect) ||
		(!contains(m.Methods, "private_key_jwt") && !(len(m.Methods) == 0 && m.PreferredMethod == "private_key_jwt")) {
		return errors.New("unexpected ChatGPT client metadata")
	}
	return nil
}

// verifyChatGPTAssertion verifies the provider signature and strict claim
// binding. The caller must atomically consume the returned jti in durable
// storage before exchanging an authorization code or refresh token.
// This is provider authentication only, NOT proof of human approval.
func verifyChatGPTAssertion(assertion, issuer string, keys chatGPTKeySet, now time.Time) (string, time.Time, error) {
	invalid := errors.New("invalid ChatGPT client assertion")
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 || len(assertion) > 16384 {
		return "", time.Time{}, invalid
	}
	decode := base64.RawURLEncoding.Strict().DecodeString
	h, err := decode(parts[0])
	if err != nil {
		return "", time.Time{}, invalid
	}
	var header struct {
		Alg string `json:"alg"`
		KID string `json:"kid"`
		Crit []string `json:"crit"`
	}
	if json.Unmarshal(h, &header) != nil || header.Alg != "RS256" || header.KID == "" || len(header.Crit) != 0 {
		return "", time.Time{}, invalid
	}
	var key *rsa.PublicKey
	for _, k := range keys.Keys {
		if k.KID != header.KID {
			continue
		}
		if key != nil || k.KTY != "RSA" || (k.Alg != "" && k.Alg != "RS256") || (k.Use != "" && k.Use != "sig") {
			return "", time.Time{}, invalid
		}
		n, e1 := decode(k.N)
		e, e2 := decode(k.E)
		if e1 != nil || e2 != nil || len(n) < 256 || len(n) > 1024 || len(e) == 0 || len(e) > 4 {
			return "", time.Time{}, invalid
		}
		exponent := new(big.Int).SetBytes(e).Int64()
		if exponent < 3 || exponent > 2147483647 || exponent%2 == 0 {
			return "", time.Time{}, invalid
		}
		key = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exponent)}
		if key.N.BitLen() < 2048 {
			return "", time.Time{}, invalid
		}
	}
	sig, err := decode(parts[2])
	if err != nil || key == nil {
		return "", time.Time{}, invalid
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) != nil {
		return "", time.Time{}, invalid
	}
	payload, err := decode(parts[1])
	if err != nil {
		return "", time.Time{}, invalid
	}
	var claims struct {
		Iss string `json:"iss"`
		Sub string `json:"sub"`
		Aud json.RawMessage `json:"aud"`
		JTI string `json:"jti"`
		Exp int64 `json:"exp"`
		Iat int64 `json:"iat"`
		Nbf int64 `json:"nbf"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Iss != chatGPTClientID || claims.Sub != chatGPTClientID ||
		claims.JTI == "" || len(claims.JTI) > 256 || issuer == "" {
		return "", time.Time{}, invalid
	}
	var aud string
	if json.Unmarshal(claims.Aud, &aud) != nil {
		var list []string
		if json.Unmarshal(claims.Aud, &list) != nil || len(list) != 1 {
			return "", time.Time{}, invalid
		}
		aud = list[0]
	}
	exp := time.Unix(claims.Exp, 0)
	if aud != issuer || !exp.After(now) || exp.After(now.Add(5*time.Minute)) ||
		(claims.Iat != 0 && (claims.Iat > now.Add(30*time.Second).Unix() || claims.Iat < now.Add(-5*time.Minute).Unix())) ||
		(claims.Nbf != 0 && claims.Nbf > now.Unix()) {
		return "", time.Time{}, invalid
	}
	return claims.JTI, exp, nil
}
