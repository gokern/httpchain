# `httpchain`: the canonical net/http middleware chain

[![CI](https://github.com/gokern/httpchain/actions/workflows/ci.yml/badge.svg)](https://github.com/gokern/httpchain/actions/workflows/ci.yml)
[![Lint](https://github.com/gokern/httpchain/actions/workflows/lint.yml/badge.svg)](https://github.com/gokern/httpchain/actions/workflows/lint.yml)
[![License](https://img.shields.io/github/license/gokern/httpchain)](LICENSE)

Middleware for `net/http` servers that every service needs and no two copies
agree on: trace context, hygiene, an access log, admission, a request budget
and a panic barrier.

## License

MIT, see [LICENSE](LICENSE).
