# Mangarium web UI

React + Vite + TypeScript frontend, embedded into the Go binary at build time (see
`embed.go` and the top-level [`README.md`](../README.md#building-it-yourself) for the full
build/dev workflow).

```bash
npm install
npm run dev      # dev server on :5173, proxies /api to a backend on :8080
npm run build    # outputs to dist/, which the Go binary embeds
npm run lint
```
