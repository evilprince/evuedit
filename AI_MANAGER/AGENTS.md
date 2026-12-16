# AI Development Rules

## General

- Understand the existing code before modifying it.
- Follow the documented architecture.
- Never introduce unnecessary dependencies.
- Avoid duplicate implementations.
- Prefer reusable and maintainable components.

## Coding

- Follow existing naming conventions.
- Keep functions small and focused.
- Wrap each function body in `try` / `catch`.
- Handle errors consistently.
- Log at `info` on entry to a controller or handler, and at `error` inside the `catch` block.
- Avoid hardcoded configuration.
- Use environment variables for secrets.

### Language-specific error handling

Apply the intent of the `try` / `catch` rule using the language's idioms. In Go, return and check errors explicitly; do not add blanket `panic`/`recover` wrappers to imitate exceptions. Log handler entry and errors through the project's established logging approach.

## Database

- Follow `DATABASE.md`.
- Never change existing schemas without approval.
- Add indexes where required.
- Consider backward compatibility.

## API

- Follow `API_SPEC.md`.
- Maintain consistent response structures.
- Validate all incoming requests.
- Implement appropriate authentication and authorization.

## Testing

- Write unit tests for business logic.
- Write integration tests for APIs.
- Never remove existing tests to make an implementation pass.
- Run lint, build, and the relevant tests before completion.

## Before completing any task

- Review the changes.
- Check for security issues.
- Check for breaking changes.
- Update the relevant documentation.
- Report the tests that were executed and their results.
