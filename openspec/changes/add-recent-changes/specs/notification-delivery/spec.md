# Spec Delta

## MODIFIED Requirements

### Requirement: State directory safety

tail-watch SHALL create `state_dir` and its subdirectories with mode 0700 and write
files with mode 0600. Files SHALL hold only event payloads, incident records, the
monitors, routes and silences made in the UI, and the changes defined by
`tailnet-changes`, and never sink URLs, secrets or sink headers. tail-watch SHALL log a warning when
`state_dir` is readable by group or others.

#### Scenario: Secrets never persisted

- **WHEN** a disk-queued webhook sink has a secret and an auth header
- **THEN** no file under `state_dir` contains the URL, the secret or the
  header value

#### Scenario: Only listed data in a change

- **WHEN** a monitored node changes and the change is recorded
- **THEN** the file holds only the fields listed in `tailnet-changes`
