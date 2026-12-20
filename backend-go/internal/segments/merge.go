package segments

import (
	"cmp"
	"math"
	"slices"
)

var sourceOrder = []string{"aniskip", "introdb", "theintrodb"}

const duplicateTolerance = 5 // seconds

func merge(segments []Segment) Result {
	out := emptyResult()
	for _, source := range sourceOrder {
		hasSegments := false
		for _, candidate := range segments {
			if candidate.Source != source || !valid(candidate) {
				continue
			}
			hasSegments = true
			if !slices.ContainsFunc(out.Segments, func(kept Segment) bool {
				return kept.Type == candidate.Type && near(kept, candidate)
			}) {
				out.Segments = append(out.Segments, candidate)
			}
		}
		if hasSegments {
			out.Sources = append(out.Sources, source)
		}
	}

	slices.SortStableFunc(out.Segments, func(a, b Segment) int {
		return cmp.Compare(a.Start, b.Start)
	})
	return out
}

func valid(s Segment) bool {
	if math.IsNaN(s.Start) || math.IsInf(s.Start, 0) || s.Start < 0 {
		return false
	}
	return s.End == nil || (*s.End > s.Start && !math.IsInf(*s.End, 0))
}

func near(a, b Segment) bool {
	if a.Start > b.Start {
		a, b = b, a
	}
	return a.End == nil || b.Start-*a.End <= duplicateTolerance
}
