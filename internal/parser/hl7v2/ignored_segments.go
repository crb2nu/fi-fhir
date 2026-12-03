//go:build !ignoredsegmentleak

package hl7v2

import "fmt"

// ignoredSegmentWarningCode is the parse warning the strict A01 kernel records
// for each segment it admits only because the source profile names it in
// hl7v2.tolerance.ignored_segments.
const ignoredSegmentWarningCode = "IGNORED_SEGMENT"

// recordIgnoredSegment records that the segment at index (0-based, the
// position in the message) was admitted and dropped under the source
// profile's ignored-segment list. It names the segment and its position and
// deliberately nothing else: an ignored segment's fields are message content
// (NK1 is a next of kin, IN1 an insured), and the warning travels to the
// operator trace and the stored diagnostics.
func (p *Parser) recordIgnoredSegment(index int, segment Segment) {
	p.addWarning(
		"syntactic",
		ignoredSegmentWarningCode,
		fmt.Sprintf("segment %s at message position %d was ignored under the source profile's ignored_segments list", segment.ID, index),
		fmt.Sprintf("segments[%d].%s", index, segment.ID),
	)
}

// withoutIgnoredSegments removes every segment the profile ignores before any
// mapper runs, so "ignored" holds structurally: no A01 mapping code, today's or
// a later one that reads PD1 or OBX, can see an ignored segment's content. It
// removes exactly what validateStrictA01Structure admitted as ignored: a core
// segment or NTE stays even if a hand-built profile lists it (the compiler
// refuses such a list).
func (p *Parser) withoutIgnoredSegments(segments []Segment) []Segment {
	kept := segments[:0:0]
	for _, segment := range segments {
		if _, core := strictA01CoreSegmentOrder(segment.ID); !core && segment.ID != "NTE" && p.profile.IsSegmentIgnored(segment.ID) {
			continue
		}
		kept = append(kept, segment)
	}
	return kept
}
