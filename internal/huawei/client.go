// Package huawei implements a minimal client for the web API exposed by
// Huawei-based LTE/5G routers (the "flybox" style CPEs), covering just what's
// needed to authenticate and send an SMS: session/CSRF token bootstrap,
// password_type=4 challenge-response login, and the sms/send-sms call.
package huawei

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/pbkdf2"
)

// APIError represents an <error><code>...</code></error> response from the router.
type APIError struct {
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("huawei api error %s: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("huawei api error %s", e.Code)
}

// Client is a stateful, concurrency-safe client for a single router.
// The router only tracks one rotating set of CSRF tokens per session, so all
// requests are serialized through mu.
type Client struct {
	baseURL    string
	username   string
	password   string
	httpClient *http.Client

	mu        sync.Mutex
	sessionID string
	tokens    []string
	loggedIn  bool
}

func New(baseURL, username, password string) *Client {
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		username: username,
		password: password,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

type sesTokInfoResponse struct {
	XMLName xml.Name `xml:"response"`
	SesInfo string   `xml:"SesInfo"`
	TokInfo string   `xml:"TokInfo"`
}

type errorResponse struct {
	XMLName xml.Name `xml:"error"`
	Code    string   `xml:"code"`
	Message string   `xml:"message"`
}

func checkForError(body []byte) error {
	trimmed := bytes.TrimSpace(body)
	if !bytes.Contains(trimmed, []byte("<error>")) {
		return nil
	}
	var e errorResponse
	if err := xml.Unmarshal(body, &e); err != nil {
		return fmt.Errorf("received error response but failed to parse it: %w", err)
	}
	return &APIError{Code: e.Code, Message: e.Message}
}

// splitTokens extracts one or more CSRF tokens from repeated/combined
// __RequestVerificationToken header values. Different firmware builds send
// multiple pre-issued tokens joined with '#', ',' or as repeated headers.
func splitTokens(values []string) []string {
	var out []string
	for _, v := range values {
		for _, part := range strings.FieldsFunc(v, func(r rune) bool {
			return r == '#' || r == ',' || r == ' '
		}) {
			part = strings.TrimSpace(part)
			if part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// The router's real login (extracted from its own served JS) is a two-step
// SCRAM-like exchange over /api/user/challenge_login + /api/user/authentication_login,
// not the classic single-request password_type=4 hash huawei-lte-api uses.
// All intermediate values are hex strings, mirroring the JS implementation
// (built on forge.js) exactly so the server-side derivation matches.

func randomNonceHex() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// pbkdf2Hex mirrors forge.pbkdf2(password, saltBytes, iterations, 32, "sha256").
func pbkdf2Hex(password, saltHex string, iterations int) (string, error) {
	salt, err := hex.DecodeString(saltHex)
	if err != nil {
		return "", fmt.Errorf("decoding salt: %w", err)
	}
	derived := pbkdf2.Key([]byte(password), salt, iterations, 32, sha256.New)
	return hex.EncodeToString(derived), nil
}

// hmacSHA256Hex mirrors the JS helper A(e,t): HMAC-SHA256 with key=keyRaw over
// message=hexToBytes(messageHex).
func hmacSHA256Hex(keyRaw []byte, messageHex string) (string, error) {
	msg, err := hex.DecodeString(messageHex)
	if err != nil {
		return "", fmt.Errorf("decoding hmac message: %w", err)
	}
	mac := hmac.New(sha256.New, keyRaw)
	mac.Write(msg)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func clientKeyHex(saltedPasswordHex string) (string, error) {
	return hmacSHA256Hex([]byte("Client Key"), saltedPasswordHex)
}

func serverKeyHex(saltedPasswordHex string) (string, error) {
	return hmacSHA256Hex([]byte("Server Key"), saltedPasswordHex)
}

// sha256OfHex mirrors forge.md.sha256 over hexToBytes(hexInput) (used for StoredKey).
func sha256OfHex(hexInput string) (string, error) {
	b, err := hex.DecodeString(hexInput)
	if err != nil {
		return "", fmt.Errorf("decoding sha256 input: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// sha256OfString mirrors the plain-string SHA256 helper used for hashOldNewPwd
// (hashes the literal characters, not hex-decoded bytes).
func sha256OfString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func xorHex(aHex, bHex string) (string, error) {
	a, err := hex.DecodeString(aHex)
	if err != nil {
		return "", err
	}
	b, err := hex.DecodeString(bHex)
	if err != nil {
		return "", err
	}
	if len(a) != len(b) {
		return "", fmt.Errorf("xorHex: length mismatch %d vs %d", len(a), len(b))
	}
	out := make([]byte, len(a))
	for i := range a {
		out[i] = a[i] ^ b[i]
	}
	return hex.EncodeToString(out), nil
}

func (c *Client) fetchSesTokInfoLocked(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/webserver/SesTokInfo", nil)
	if err != nil {
		return err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if err := checkForError(body); err != nil {
		return err
	}
	var parsed sesTokInfoResponse
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return fmt.Errorf("parsing SesTokInfo response: %w", err)
	}
	sesInfo := parsed.SesInfo
	if idx := strings.IndexByte(sesInfo, '='); idx >= 0 {
		sesInfo = sesInfo[idx+1:]
	}
	if sesInfo == "" || parsed.TokInfo == "" {
		return errors.New("SesTokInfo response missing session or token")
	}
	c.sessionID = sesInfo
	c.tokens = []string{parsed.TokInfo}
	return nil
}

// doRequestLocked issues an authenticated request, consuming one CSRF token
// and refreshing session/tokens from the response. Callers must hold mu.
func (c *Client) doRequestLocked(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	if c.sessionID == "" || len(c.tokens) == 0 {
		if err := c.fetchSesTokInfoLocked(ctx); err != nil {
			return nil, err
		}
	}
	token := c.tokens[0]
	c.tokens = c.tokens[1:]

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
	}
	req.Header.Set("Cookie", "SessionID="+c.sessionID)
	req.Header.Set("__RequestVerificationToken", token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if newTokens := splitTokens(resp.Header.Values("__RequestVerificationToken")); len(newTokens) > 0 {
		c.tokens = newTokens
	}
	for _, ck := range resp.Cookies() {
		if ck.Name == "SessionID" {
			c.sessionID = ck.Value
		}
	}

	return respBody, checkForError(respBody)
}

type challengeLoginRequest struct {
	XMLName    xml.Name `xml:"request"`
	Username   string   `xml:"username"`
	FirstNonce string   `xml:"firstnonce"`
	Mode       int      `xml:"mode"`
}

type challengeLoginResponse struct {
	XMLName       xml.Name `xml:"response"`
	Salt          string   `xml:"salt"`
	Iterations    int      `xml:"iterations"`
	ServerNonce   string   `xml:"servernonce"`
	NewType       string   `xml:"newType"`
	NewSalt       string   `xml:"newSalt"`
	NewIterations int      `xml:"newIterations"`
}

type authenticationLoginRequest struct {
	XMLName       xml.Name `xml:"request"`
	ClientProof   string   `xml:"clientproof"`
	FinalNonce    string   `xml:"finalnonce"`
	HashOldNewPwd string   `xml:"hashOldNewPwd,omitempty"`
	NewStoredKey  string   `xml:"newStoredKey,omitempty"`
	NewServerKey  string   `xml:"newServerKey,omitempty"`
}

func (c *Client) loginLocked(ctx context.Context) error {
	if err := c.fetchSesTokInfoLocked(ctx); err != nil {
		return fmt.Errorf("fetching session token: %w", err)
	}

	firstNonce, err := randomNonceHex()
	if err != nil {
		return fmt.Errorf("generating nonce: %w", err)
	}

	challengeBody, err := xml.Marshal(challengeLoginRequest{
		Username:   c.username,
		FirstNonce: firstNonce,
		Mode:       1,
	})
	if err != nil {
		return err
	}
	fullChallengeBody := append([]byte(xml.Header), challengeBody...)

	respBody, err := c.doRequestLocked(ctx, http.MethodPost, "/api/user/challenge_login", fullChallengeBody)
	if err != nil {
		c.loggedIn = false
		return fmt.Errorf("challenge_login: %w", err)
	}

	var challenge challengeLoginResponse
	if err := xml.Unmarshal(respBody, &challenge); err != nil {
		return fmt.Errorf("parsing challenge_login response: %w", err)
	}

	saltedPassword, err := pbkdf2Hex(c.password, challenge.Salt, challenge.Iterations)
	if err != nil {
		return fmt.Errorf("deriving salted password: %w", err)
	}
	clientKey, err := clientKeyHex(saltedPassword)
	if err != nil {
		return err
	}
	storedKey, err := sha256OfHex(clientKey)
	if err != nil {
		return err
	}
	authMessage := firstNonce + "," + challenge.ServerNonce + "," + challenge.ServerNonce
	clientSignature, err := hmacSHA256Hex([]byte(authMessage), storedKey)
	if err != nil {
		return err
	}
	clientProof, err := xorHex(clientKey, clientSignature)
	if err != nil {
		return err
	}

	authReq := authenticationLoginRequest{
		ClientProof: clientProof,
		FinalNonce:  challenge.ServerNonce,
	}

	if challenge.NewType == "1" {
		newSaltedPassword, err := pbkdf2Hex(c.password, challenge.NewSalt, challenge.NewIterations)
		if err != nil {
			return fmt.Errorf("deriving new salted password: %w", err)
		}
		newClientKey, err := clientKeyHex(newSaltedPassword)
		if err != nil {
			return err
		}
		newStoredKey, err := sha256OfHex(newClientKey)
		if err != nil {
			return err
		}
		newServerKey, err := serverKeyHex(newSaltedPassword)
		if err != nil {
			return err
		}
		authReq.HashOldNewPwd = sha256OfString(newStoredKey + newServerKey + clientProof)
		authReq.NewStoredKey = newStoredKey
		authReq.NewServerKey = newServerKey
	}

	authBody, err := xml.Marshal(authReq)
	if err != nil {
		return err
	}
	fullAuthBody := append([]byte(xml.Header), authBody...)

	_, err = c.doRequestLocked(ctx, http.MethodPost, "/api/user/authentication_login", fullAuthBody)
	if err != nil {
		c.loggedIn = false
		return fmt.Errorf("authentication_login: %w", err)
	}
	c.loggedIn = true
	return nil
}

// Login performs a fresh authentication against the router.
func (c *Client) Login(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loginLocked(ctx)
}

func (c *Client) ensureLoggedInLocked(ctx context.Context) error {
	if c.loggedIn {
		return nil
	}
	return c.loginLocked(ctx)
}

func isSessionError(code string) bool {
	switch code {
	case "100002", "100003", "108001", "108002", "108003", "125001", "125002", "125003":
		return true
	default:
		return false
	}
}

type sendSMSRequest struct {
	XMLName  xml.Name `xml:"request"`
	Index    int      `xml:"Index"`
	Phones   phones   `xml:"Phones"`
	Sca      string   `xml:"Sca"`
	Content  string   `xml:"Content"`
	Length   int      `xml:"Length"`
	Reserved int      `xml:"Reserved"`
	Date     string   `xml:"Date"`
}

type phones struct {
	Phone []string `xml:"Phone"`
}

// SendSMS sends a single text message to phone, retrying once with a fresh
// login if the router reports the session/token as invalid or expired.
func (c *Client) SendSMS(ctx context.Context, phone, message string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if err := c.ensureLoggedInLocked(ctx); err != nil {
		return fmt.Errorf("login: %w", err)
	}

	payload := sendSMSRequest{
		Index:    -1,
		Phones:   phones{Phone: []string{phone}},
		Sca:      "",
		Content:  message,
		Length:   utf8.RuneCountInString(message),
		Reserved: 1,
		Date:     time.Now().Format("2006-01-02 15:04:05"),
	}
	xmlBody, err := xml.Marshal(payload)
	if err != nil {
		return err
	}
	fullBody := append([]byte(xml.Header), xmlBody...)

	_, err = c.doRequestLocked(ctx, http.MethodPost, "/api/sms/send-sms", fullBody)
	if err == nil {
		return nil
	}

	var apiErr *APIError
	if errors.As(err, &apiErr) && isSessionError(apiErr.Code) {
		c.loggedIn = false
		if loginErr := c.loginLocked(ctx); loginErr != nil {
			return fmt.Errorf("re-login after session error (%v): %w", err, loginErr)
		}
		_, err = c.doRequestLocked(ctx, http.MethodPost, "/api/sms/send-sms", fullBody)
	}
	return err
}
