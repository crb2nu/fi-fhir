//go:build capturedenyleak

package session

// Negative-control twin of redact_capture_deny.go. Do not fix this file. Its
// whole job is to leak: it turns the capture redactor's default deny off, so a
// Z-segment, any other segment outside the table, and a line that is not a
// segment pass through unmasked, as they did before default deny existed.
// `make capture-redactor-negative-control` runs the redactor's tests under this
// tag and requires TestRedactCapturedHL7v2_DefaultDenyMasksEveryUnlistedSegment
// to fail on its sentinel.
const captureDefaultDeny = false
