# GoMeet Coding Rules

This project values simple, readable Go over clever code.

## Core Principles

- Prefer KISS: choose the simplest design that solves the current problem.
- Prefer explicit code when it is easier for a human to read.
- Do not add abstractions before there is a clear need.
- Do not optimize before there is a measured problem.
- Keep code boring, direct, and easy to debug.
- Make behavior obvious from names, tests, and control flow.
- Use DRY carefully: remove duplication when it improves clarity, not just to reduce lines.
- Follow TDD for behavior changes: red, green, then small refactor.

## Go Style

- Use the standard library first.
- Keep packages small and cohesive.
- Keep functions short enough to understand without jumping around.
- Prefer concrete types until an interface is actually needed.
- Define interfaces at the consumer boundary, not at the implementation boundary.
- Return errors with enough context to diagnose the failing operation.
- Avoid global mutable state.
- Avoid goroutines, channels, caches, reflection, and generics unless they are clearly needed.
- Use `time.Time` and `time.Duration` for time logic, not raw integers or strings.
- Run `gofmt` on touched Go files.

## Module Design

- Build deep modules: a small public surface with meaningful behavior behind it.
- Keep interfaces clear and narrow.
- Do not expose internal details just to make testing easier.
- Keep domain rules independent from HTTP, SQLite, Google, Stripe, and email integrations.
- Put business logic in domain packages first; call it from handlers and repositories.
- Prefer one clear path through the code over many configurable paths.

## Testing

- Start behavior changes with a failing test.
- Test domain rules before wiring HTTP or database code.
- Keep tests readable and explicit.
- Prefer table tests only when they make the intent clearer.
- Avoid mocking when a small fake or pure function test is simpler.
- Every completed ticket should pass:

```bash
go test ./...
```

## Refactoring

- Refactor only after tests are green.
- Refactor toward clarity, not cleverness.
- Keep refactors small and mechanical.
- Do not mix broad refactors with behavior changes.
- Leave duplication in place if extracting it would make the code harder to follow.

## What Good Code Means Here

Good code in this repository is:

- easy to read,
- easy to test,
- easy to change,
- explicit about business rules,
- boring in the best way,
- free of premature abstractions and premature optimizations.
