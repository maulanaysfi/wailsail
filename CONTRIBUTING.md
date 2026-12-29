# Contributing to wailsail

Thanks for contributing! Keep changes focused, small, and easy to review.

## Workflow

1. Fork the repository and clone your fork.
2. Create a branch from `dev`:
   ```bash
   git fetch origin
   git checkout -b fix/short-description origin/dev
   ```
3. Make your changes and run the local checks (see below).
4. Commit using clear messages (Conventional Commits style preferred, e.g. `fix(helm): ...`, `feat(ui): ...`, `docs(readme): ...`).
5. Push your branch and open a Pull Request against `dev` explaining what changed, why, and how you tested it. Include a screenshot for UI changes.

## Local Setup & Checks

See [README.md](README.md#build-from-source) for Go, Node.js, Wails v3, and Linux CGO prerequisites (`GTK4` + `WebKitGTK 6.0`).

Before opening a PR, run:

```bash
./scripts/build.sh --test-only
```

This runs frontend type-checking (`svelte-check`), frontend unit tests, the Vite production build, and Go `vet`, `build`, and `test -race`.

## Project Notes

- **Wails v3 bindings**: Do not hand-edit `frontend/bindings/`. If you add or change exported Go service methods or models, regenerate bindings with:
  ```bash
  wails3 task common:generate:bindings
  ```
- **Release & versioning**: See [RELEASE.md](RELEASE.md). Please do not bump versions in feature or bugfix PRs.
- **Architecture & conventions**: See [AGENTS.md](AGENTS.md) for service contracts, event topics, and frontend conventions.

## Reporting Bugs & Ideas

Open a GitHub issue with steps to reproduce, your OS and Kubernetes version, and any relevant logs or screenshots.
