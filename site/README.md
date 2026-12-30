# AgentMesh website

Use Zola 0.23.6 and run `just site-serve` from the repository root.
Run `just site-check` to validate internal links and build `site/public/`.
The development container includes Zola.

Add guides under `content/docs/` with a title, description, weight and group.
Use `@/docs/filename.md` for internal links. The sidebar, page navigation,
sitemap and local search index use the same content. Keep the getting started
program synchronized with `examples/quickstart/main.go`. Run
`go test -count=1 ./examples/quickstart` to check both published copies.

Use `extra.version` in `zola.toml` for the release tag. Keep install commands and source links on the same tag. Put migration steps in the root changelog.

The Documentation workflow checks pull requests and publishes site changes
from `main` to GitHub Pages. Select **GitHub Actions** as the Pages source.
If the public URL changes, update `base_url` in `zola.toml` before deployment.

Refresh the interactive comparison with `go run ./examples/compare_policies > site/static/returns.html`. The example test checks the published page against the Go renderer.
