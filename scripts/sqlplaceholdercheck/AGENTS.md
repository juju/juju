# SQL placeholder checker

- Keep query selection sink-based; do not add dynamic dataflow analysis.
- Add a test for each new sink or exclusion.
- Preserve the ignore directive's requirement for a reason and report unused
  directives.
- See the package documentation in `main.go` for the checker design and limits.
