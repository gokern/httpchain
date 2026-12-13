# Changelog

Notable changes to `httpchain`. Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
versions follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## Unreleased

### Changed

- `TypeOnlyErrors` records no exception event on a span that ends with a 4xx `http.response.status_code`. A generated server calls `RecordError` for every request it refuses, and a trace backend turns each exception event into an error record, so a caller's mistake (a malformed body, an unknown credential) raised an alert in the service that answered it correctly. The events are held until `End`; a 5xx, a 2xx and a span with no status keep them, and the span's own status is not touched.

## 0.1.0 — 2026-12-12

Initial release.

### Added

- `Wrap` and the `Middleware` type.
- `TraceContext`, `IdentityHeaders` and `BodyLimit`.
- `RequestLogger`, which writes one access line per request (method, path, first final status, bytes written, `duration` in milliseconds) and carries the request context so a logger hook can add trace identifiers. The method and path are read before the handler runs, so a handler that rewrites the shared request does not change the line. A 5xx status is logged at Warn and every other status at Info: an access line is a record, never an alert. The field names are not stable before v1.
- `WithLevel`, a `RequestLogger` option that chooses the level of each access line from its status.
- `KnownMethod`, which returns a standard HTTP method as it is and `_OTHER` for any other token, for metric labels, log fields and error reports. `RequestLogger` uses it, and `Admission` labels its instruments the same way.
- The exported `ResponseRecorder` that `RequestLogger` and `Recovery` are built on.
- `Admission` with the `http.server.active_requests` and `http.server.shed_requests` instruments.
- `Budget` and `ResponseWriteMargin`.
- `Recovery`, which reports a panic once as a `*panics.Panic` together with the request and answers through an `http.Handler`, and `AbortConnection`.
- `TypeOnlyErrors`, which wraps a `trace.TracerProvider` so its spans record an error's type (`exception.type`) and a fixed `exception.message` instead of the error's text. A generated server records every decode failure on its span, and that text quotes what the client sent.
- `ErrInvalidConfig`, wrapped by every constructor that rejects its input.
