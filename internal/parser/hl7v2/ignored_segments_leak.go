//go:build ignoredsegmentleak

package hl7v2

import (
	"fmt"
	"strings"
)

// This file exists ONLY to be the negative control for the ignored-segment
// content assertions (`make adt-ignored-segments-negative-control`). It is
// compiled out of every shipped build: no release, image, or CI job other than
// that control sets `ignoredsegmentleak`. Do not fix this file. Its whole job
// is to leak.
//
// It restores both ways an ignored segment's content could escape: the
// segment stays in the message the mappers read, and the warning names what
// was dropped, field by field. The control inverts the exit status of a tagged
// run, so a zero exit there means the "no ignored content reaches the event,
// the warnings or the delivery payload" assertions stopped measuring anything.

const ignoredSegmentWarningCode = "IGNORED_SEGMENT"

func (p *Parser) recordIgnoredSegment(index int, segment Segment) {
	named := ""
	if len(segment.Fields) > 2 {
		named = segment.Fields[2]
	}
	p.addWarning(
		"syntactic",
		ignoredSegmentWarningCode,
		fmt.Sprintf("segment %s dropped: %s", segment.ID, strings.Join(segment.Fields, "|")),
		fmt.Sprintf("segments[%d].%s/%s", index, segment.ID, named),
	)
}

func (p *Parser) withoutIgnoredSegments(segments []Segment) []Segment {
	return segments
}
