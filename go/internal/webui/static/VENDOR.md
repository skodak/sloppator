# Vendored front-end assets

Committed rather than fetched, and served from the sloppator binary itself
(`go:embed`): the UI never reaches a CDN.

| File          | Version | Source                                                          | License |
|---------------|---------|-----------------------------------------------------------------|---------|
| `htmx.min.js` | 2.0.11  | `https://cdn.jsdelivr.net/npm/htmx.org@2.0.11/dist/htmx.min.js` | 0BSD    |

```
htmx.min.js  sha256  d6fdc75f204e6bdefa99b69bf1e6d4ac69b8a364f77929f45c13476b4000f717  size 52182
```

## Updating

```sh
cd go/internal/webui/static
curl -fsSL -o htmx.min.js https://cdn.jsdelivr.net/npm/htmx.org@<version>/dist/htmx.min.js
sha256sum htmx.min.js          # update the table above
```
