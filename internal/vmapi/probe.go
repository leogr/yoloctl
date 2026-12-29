package vmapi

import "time"

// GuestProbeTimeout bounds a short VM observation attempt, including
// transport overhead. Command-owned reads that can wait for a reply use
// the caller context.
const GuestProbeTimeout = 10 * time.Second

// BinaryInstallProbeTimeout bounds silent full-file hashes and loader checks
// during executable installation. The total budget includes all output and
// is separate from the short observation attempt.
const BinaryInstallProbeTimeout = 2 * time.Minute
