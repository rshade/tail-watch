# Spec Delta

## MODIFIED Requirements

### Requirement: Readings are held in memory only

tail-watch SHALL keep the latest two readings of each source, and the figures computed
from earlier ones only as the monitor-history capability allows, in memory. Readings
MUST NOT be written to `collector.state_dir`, exported on `/metrics`, or put in an event
payload.

#### Scenario: Restart

- **WHEN** the collector restarts
- **THEN** no figure from before the restart is shown, and rates appear after the second
  reading
