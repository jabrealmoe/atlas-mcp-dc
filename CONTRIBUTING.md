# Contributing

This repository doesn't have a licence yet. Ask the maintainer about contribution terms before you send code.

1. Read the [status](docs/STATUS.md), [threat model](docs/THREAT_MODEL.md) and [project rules](CLAUDE.md).
2. Use a feature branch and keep each pull request focused.
3. To add a tool, find its operation in the pinned spec. Add its metadata, evidence, code and fake responses, then add a working call to `validArgs` in `internal/app/app_test.go`. The access tests will then include it.
4. Run the commands in `CLAUDE.md`.
5. In the pull request, explain security effects, test results and known gaps. Don't say that mock tests prove a tool works on a live instance.

Write your own test data. Don't copy Atlassian's specs or descriptions, or responses from a real instance.
