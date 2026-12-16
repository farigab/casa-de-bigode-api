package httpapi

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	googleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL = "https://oauth2.googleapis.com/token"
	googleKeysURL  = "https://www.googleapis.com/oauth2/v3/certs"
)

type googleJWKS struct {
	Keys []struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		Use string `json:"use"`
		Alg string `json:"alg"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

type cachedKeys struct {
	keys      googleJWKS
	expiresAt time.Time
}

var googleKeyCache struct {
	sync.Mutex
	value cachedKeys
}

type googleClaims struct {
	Issuer        string          `json:"iss"`
	Subject       string          `json:"sub"`
	Audience      json.RawMessage `json:"aud"`
	ExpiresAt     int64           `json:"exp"`
	IssuedAt      int64           `json:"iat"`
	Nonce         string          `json:"nonce"`
	Email         string          `json:"email"`
	EmailVerified bool            `json:"email_verified"`
	Name          string          `json:"name"`
}

func (s *Server) googleStart(w http.ResponseWriter, r *http.Request) {
	if s.cfg.GoogleClientID == "" || s.cfg.GoogleSecret == "" || s.cfg.GoogleRedirectURL == "" {
		writeError(w, http.StatusServiceUnavailable, "google_not_configured", "Login Google ainda não está configurado no servidor")
		return
	}
	state, err := randomSecret(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível iniciar o login Google")
		return
	}
	nonce, err := randomSecret(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "Não foi possível iniciar o login Google")
		return
	}
	setTransientCookie(w, s.cfg, "cdb_oauth_state", state)
	setTransientCookie(w, s.cfg, "cdb_oauth_nonce", nonce)
	query := url.Values{
		"client_id": {s.cfg.GoogleClientID}, "redirect_uri": {s.cfg.GoogleRedirectURL}, "response_type": {"code"},
		"scope": {"openid email profile"}, "state": {state}, "nonce": {nonce}, "prompt": {"select_account"},
	}
	http.Redirect(w, r, googleAuthURL+"?"+query.Encode(), http.StatusFound)
}

func (s *Server) googleCallback(w http.ResponseWriter, r *http.Request) {
	fail := func() { http.Redirect(w, r, s.cfg.AppOrigin+"/?auth_error=google", http.StatusFound) }
	stateCookie, stateErr := r.Cookie("cdb_oauth_state")
	nonceCookie, nonceErr := r.Cookie("cdb_oauth_nonce")
	clearTransientCookie(w, s.cfg, "cdb_oauth_state")
	clearTransientCookie(w, s.cfg, "cdb_oauth_nonce")
	if stateErr != nil || nonceErr != nil || stateCookie.Value == "" || nonceCookie.Value == "" ||
		subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("state")), []byte(stateCookie.Value)) != 1 || r.URL.Query().Get("error") != "" {
		fail()
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		fail()
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	idToken, err := s.exchangeGoogleCode(ctx, code)
	if err != nil {
		s.logger.Warn("google code exchange failed", "error", err)
		fail()
		return
	}
	claims, err := verifyGoogleIDToken(ctx, idToken, s.cfg.GoogleClientID, nonceCookie.Value)
	if err != nil || !claims.EmailVerified || claims.Subject == "" {
		s.logger.Warn("google identity validation failed", "error", err)
		fail()
		return
	}
	email, ok := normalizeEmail(claims.Email)
	if !ok {
		fail()
		return
	}
	current, err := s.googleUser(ctx, claims.Subject, email, claims.Name)
	if err != nil {
		s.logger.Error("resolve google user", "error", err)
		fail()
		return
	}
	if err := s.createSession(w, r, current.ID); err != nil {
		s.logger.Error("create google session", "error", err)
		fail()
		return
	}
	http.Redirect(w, r, s.cfg.AppOrigin+"/?auth=google", http.StatusFound)
}

func (s *Server) exchangeGoogleCode(ctx context.Context, code string) (string, error) {
	form := url.Values{"code": {code}, "client_id": {s.cfg.GoogleClientID}, "client_secret": {s.cfg.GoogleSecret},
		"redirect_uri": {s.cfg.GoogleRedirectURL}, "grant_type": {"authorization_code"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, googleTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("Google token endpoint rejected the authorization code")
	}
	var token struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&token); err != nil {
		return "", err
	}
	if token.IDToken == "" {
		return "", errors.New("Google response did not contain an ID token")
	}
	return token.IDToken, nil
}

func verifyGoogleIDToken(ctx context.Context, token, clientID, nonce string) (googleClaims, error) {
	var claims googleClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return claims, errors.New("malformed Google ID token")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return claims, err
	}
	var header struct {
		Algorithm string `json:"alg"`
		KeyID     string `json:"kid"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil || header.Algorithm != "RS256" || header.KeyID == "" {
		return claims, errors.New("unsupported Google ID token signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return claims, errors.New("malformed Google ID token claims")
	}
	if claims.Issuer != "https://accounts.google.com" && claims.Issuer != "accounts.google.com" {
		return claims, errors.New("unexpected Google ID token issuer")
	}
	if !audienceContains(claims.Audience, clientID) || claims.Subject == "" ||
		subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(nonce)) != 1 {
		return claims, errors.New("Google ID token audience, subject, or nonce did not match")
	}
	now := time.Now().Unix()
	if claims.ExpiresAt <= now || claims.IssuedAt > now+60 || now-claims.IssuedAt > 10*60 {
		return claims, errors.New("Google ID token has expired or is too old")
	}
	key, err := googlePublicKey(ctx, header.KeyID, false)
	if err != nil {
		key, err = googlePublicKey(ctx, header.KeyID, true)
	}
	if err != nil {
		return claims, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return claims, err
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature); err != nil {
		return claims, errors.New("Google ID token signature is invalid")
	}
	return claims, nil
}

func audienceContains(raw json.RawMessage, clientID string) bool {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single == clientID
	}
	var multiple []string
	if json.Unmarshal(raw, &multiple) == nil {
		for _, item := range multiple {
			if item == clientID {
				return true
			}
		}
	}
	return false
}

func googlePublicKey(ctx context.Context, keyID string, forceRefresh bool) (*rsa.PublicKey, error) {
	googleKeyCache.Lock()
	if !forceRefresh && time.Now().Before(googleKeyCache.value.expiresAt) {
		for _, key := range googleKeyCache.value.keys.Keys {
			if key.Kid == keyID && key.Kty == "RSA" && (key.Use == "" || key.Use == "sig") && (key.Alg == "" || key.Alg == "RS256") {
				publicKey, err := rsaKey(key.N, key.E)
				googleKeyCache.Unlock()
				return publicKey, err
			}
		}
		googleKeyCache.Unlock()
		return nil, errors.New("Google signing key not found")
	}
	googleKeyCache.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, googleKeysURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("could not load Google signing keys")
	}
	var keys googleJWKS
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1024*1024)).Decode(&keys); err != nil {
		return nil, err
	}
	expiresAt := time.Now().Add(time.Hour)
	if maxAge := resp.Header.Get("Cache-Control"); strings.Contains(maxAge, "max-age=") {
		value := strings.SplitN(strings.SplitN(maxAge, "max-age=", 2)[1], ",", 2)[0]
		if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 && seconds < 24*60*60 {
			expiresAt = time.Now().Add(time.Duration(seconds) * time.Second)
		}
	}
	googleKeyCache.Lock()
	googleKeyCache.value = cachedKeys{keys: keys, expiresAt: expiresAt}
	googleKeyCache.Unlock()
	for _, key := range keys.Keys {
		if key.Kid == keyID && key.Kty == "RSA" && (key.Use == "" || key.Use == "sig") && (key.Alg == "" || key.Alg == "RS256") {
			return rsaKey(key.N, key.E)
		}
	}
	return nil, errors.New("Google signing key not found")
}

func rsaKey(modulus, exponent string) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(modulus)
	if err != nil {
		return nil, err
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(exponent)
	if err != nil || len(eBytes) == 0 || len(eBytes) > 4 {
		return nil, errors.New("invalid Google RSA public key")
	}
	e := 0
	for _, b := range eBytes {
		e = e<<8 | int(b)
	}
	if e < 3 || e%2 == 0 || len(nBytes) < 256 {
		return nil, errors.New("invalid Google RSA public key")
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}, nil
}

func (s *Server) googleUser(ctx context.Context, subject, email, name string) (user, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return user{}, err
	}
	defer tx.Rollback(ctx)
	var current user
	err = tx.QueryRow(ctx, `SELECT u.id::text,u.email,u.display_name FROM oauth_identities i JOIN users u ON u.id=i.user_id WHERE i.provider='google' AND i.subject=$1`, subject).
		Scan(&current.ID, &current.Email, &current.DisplayName)
	if err == nil {
		if _, err := tx.Exec(ctx, `UPDATE users SET email=$2,display_name=COALESCE(NULLIF($3,''),display_name),updated_at=now() WHERE id=$1`, current.ID, email, name); err != nil {
			return user{}, err
		}
		current.Email = email
		if name != "" {
			current.DisplayName = name
		}
		return current, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return user{}, err
	}
	var existingPassword pgtype.Text
	err = tx.QueryRow(ctx, `SELECT id::text,email,display_name,password_hash FROM users WHERE email=$1`, email).
		Scan(&current.ID, &current.Email, &current.DisplayName, &existingPassword)
	if errors.Is(err, pgx.ErrNoRows) {
		id, idErr := randomID()
		if idErr != nil {
			return user{}, idErr
		}
		if name == "" {
			name = strings.Split(email, "@")[0]
		}
		err = tx.QueryRow(ctx, `INSERT INTO users(id,email,display_name,legacy_import_allowed) VALUES($1,$2,$3,FALSE) RETURNING id::text,email,display_name`, id, email, name).
			Scan(&current.ID, &current.Email, &current.DisplayName)
	} else if err == nil {
		// Never attach Google login to a password account by matching email alone.
		// A deliberate account-linking flow can be added after the user authenticates both methods.
		if existingPassword.Valid {
			return user{}, errors.New("email already belongs to a native account")
		}
		if name != "" {
			_, err = tx.Exec(ctx, `UPDATE users SET display_name=$2,updated_at=now() WHERE id=$1`, current.ID, name)
			current.DisplayName = name
		}
	}
	if err != nil {
		return user{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO oauth_identities(provider,subject,user_id) VALUES('google',$1,$2)`, subject, current.ID); err != nil {
		return user{}, err
	}
	return current, tx.Commit(ctx)
}

func randomSecret(size int) (string, error) {
	var bytes = make([]byte, size)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func setTransientCookie(w http.ResponseWriter, cfg Config, name, value string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/api/auth/google", MaxAge: 600,
		Expires: time.Now().Add(10 * time.Minute), HttpOnly: true, Secure: cfg.CookieSecure, SameSite: cfg.CookieSameSite})
}

func clearTransientCookie(w http.ResponseWriter, cfg Config, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/api/auth/google", MaxAge: -1,
		Expires: time.Unix(1, 0), HttpOnly: true, Secure: cfg.CookieSecure, SameSite: cfg.CookieSameSite})
}
