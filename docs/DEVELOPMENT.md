# Developer guide

## Project layout

```
cmd/smsapi/        Entrypoint: reads config from the environment, wires everything up
internal/huawei/   Client for the router's web API (session, login, send-sms)
internal/httpapi/  Gin HTTP layer: routes, handlers, embedded Swagger UI page
openapi.go         Embeds openapi.yaml into the binary (go:embed)
openapi.yaml       OpenAPI 3 spec, served at /openapi.yaml and rendered at /docs
```

The HTTP layer depends on the router client only through the small
`httpapi.SMSClient` interface, so it can be tested with a fake and other
backends could be plugged in.

## Building and running

```sh
go build -o bin/smsapi ./cmd/smsapi

ROUTER_PASSWORD='...' ROUTER_BASE_URL='http://192.168.10.1' ./bin/smsapi
```

Useful checks before sending a PR:

```sh
gofmt -l .        # must print nothing
go vet ./...
go test ./...
go build ./...
```

To try it against a real router you need to be on the router's LAN. Note
that many Huawei routers allow only **one** admin session at a time, so
log out of the router's web UI while testing.

## The router's login protocol

This is the part that makes this project exist: the H153-381 does **not**
use the classic single-request `password_type=4` login implemented by
libraries such as `huawei-lte-api`. Instead it uses a two-step,
SCRAM-like challenge/response exchange. The algorithm below was
reverse-engineered from the JavaScript the router itself serves
(`/js/main.js`, built on forge.js); it is implemented in
`internal/huawei/client.go`.

1. **Session bootstrap** — `GET /api/webserver/SesTokInfo` returns a
   `SessionID` cookie and an initial CSRF token. Every subsequent request
   sends the current token in the `__RequestVerificationToken` header;
   every response may rotate the session cookie and issue one or more new
   tokens (some firmware builds join several tokens with `#`, `,` or
   spaces — see `splitTokens`).

2. **Challenge** — `POST /api/user/challenge_login` with the username, a
   random 32-byte client nonce (hex) and `mode=1`. The router replies
   with `salt`, `iterations` and `servernonce`.

3. **Proof** — the client derives, all values as hex strings (mirroring
   the forge.js implementation exactly):

   ```
   saltedPassword  = PBKDF2-HMAC-SHA256(password, salt, iterations, 32 bytes)
   clientKey       = HMAC-SHA256(key="Client Key", msg=hexDecode(saltedPassword))
   storedKey       = SHA256(hexDecode(clientKey))
   authMessage     = firstNonce + "," + serverNonce + "," + serverNonce
   clientSignature = HMAC-SHA256(key=authMessage, msg=hexDecode(storedKey))
   clientProof     = clientKey XOR clientSignature
   ```

   and sends `clientproof` + `finalnonce` (= the server nonce) to
   `POST /api/user/authentication_login`.

4. **Forced re-hash** — if the challenge response includes `newType=1`,
   the router wants the credential re-derived with a new salt/iteration
   count; the client must also send `newStoredKey`, `newServerKey` and
   `hashOldNewPwd = SHA256(newStoredKey + newServerKey + clientProof)`
   (plain string concatenation, hashed as literal characters).

Requests and responses are XML. Errors come back as
`<error><code>...</code></error>` even with HTTP 200; `checkForError`
converts them to `*huawei.APIError`. Session-expiry codes (`100002`,
`108003`, `125001`…) trigger one automatic re-login and retry in
`SendSMS` (see `isSessionError`).

The client serializes all router traffic through a mutex because the
router tracks a single rotating token set per session — concurrent
requests would race on tokens and get rejected.

## Adding an API endpoint

1. Add the handler in `internal/httpapi/handlers.go` (extend the
   `SMSClient` interface if it needs new router functionality).
2. Register the route in `internal/httpapi/router.go`.
3. Document it in `openapi.yaml` — the spec is embedded at build time, so
   `/docs` picks it up automatically on the next build.

## Releases

CI (`.github/workflows/ci.yml`) runs formatting, vet, tests and a build
on every push and pull request.

Publishing a release is tag-driven (`.github/workflows/release.yml`):

```sh
git tag v1.2.3
git push origin v1.2.3
```

This builds binaries for Linux (amd64/arm64/armv7), macOS (amd64/arm64)
and Windows (amd64/arm64), attaches them (plus a `checksums.txt`) to a
GitHub Release, and pushes a multi-arch Docker image to
`ghcr.io/<owner>/<repo>` tagged with the version and `latest`. The
version string is injected with `-ldflags "-X main.version=..."` and
reported by `smsapi --version` and in the startup log line.

To build the Docker image locally:

```sh
docker build -t smsapi .
```
