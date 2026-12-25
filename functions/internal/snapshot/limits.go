package snapshot

// MaxBytes bounds stored feed snapshots so a collector cannot publish a
// snapshot that its reader would reject for size.
const MaxBytes = 2 << 20
