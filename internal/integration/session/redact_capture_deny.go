//go:build !capturedenyleak

package session

// captureDefaultDeny turns on the capture redactor's default deny: a segment
// with no entry in CaptureRedactedFields and not in CapturePassThroughSegments,
// and a line that is not a segment at all, is masked whole.
//
// redact_capture_deny_leak.go is this file's negative-control twin under the
// capturedenyleak build tag (make capture-redactor-negative-control).
const captureDefaultDeny = true
