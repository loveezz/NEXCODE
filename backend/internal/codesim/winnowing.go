package codesim

import (
	"context"
	"encoding/binary"
	"hash/crc32"
	"nexcode/internal/store"
	"slices"
	"sort"
)

const (
	Version     = "winnowing-python-v1-k15-w8"
	GramSize    = 15
	Window      = 8
	maxHashes   = 512
	peerLimit   = 128
	resultLimit = 5
	rollingBase = uint64(1000003)
)

func fingerprint(tokens []string, k, w int) []uint64 {
	values := make([]uint64, 0, len(tokens))
	for _, token := range tokens {
		if token != "COMMENT" && token != "NL" && token != "ENCODING" {
			values = append(values, uint64(crc32.ChecksumIEEE([]byte(token))))
		}
	}
	if len(values) < k+w-1 {
		return nil
	}
	factor := uint64(1)
	for range k - 1 {
		factor *= rollingBase
	}
	type windowHash struct {
		pos  int
		hash uint64
	}
	queue := make([]windowHash, 0, w)
	hashes := make([]uint64, 0, len(values)/w)
	var rolling uint64
	last := -1
	for i, value := range values {
		if i >= k {
			rolling -= values[i-k] * factor
		}
		rolling = rolling*rollingBase + value
		if i < k-1 {
			continue
		}
		if len(queue) > 0 && queue[0].pos <= i-w {
			queue = queue[1:]
		}
		for len(queue) > 0 && queue[len(queue)-1].hash >= rolling {
			queue = queue[:len(queue)-1]
		}
		queue = append(queue, windowHash{i, rolling})
		if i >= k+w-2 && queue[0].pos != last {
			hashes = append(hashes, queue[0].hash)
			last = queue[0].pos
		}
	}
	slices.Sort(hashes)
	return slices.Compact(hashes)
}

func encode(hashes []uint64) []byte {
	data := make([]byte, 0, 8*len(hashes))
	for _, hash := range hashes {
		data = binary.BigEndian.AppendUint64(data, hash)
	}
	return data
}

func overlap(a, b []byte) int {
	shared := 0
	for len(a) >= 8 && len(b) >= 8 {
		x, y := binary.BigEndian.Uint64(a), binary.BigEndian.Uint64(b)
		switch {
		case x == y:
			shared++
			a, b = a[8:], b[8:]
		case x < y:
			a = a[8:]
		default:
			b = b[8:]
		}
	}
	return shared
}

type Match struct {
	SubmissionID int64   `json:"submission_id"`
	Shared       int     `json:"shared_fingerprints"`
	Containment  float64 `json:"containment"`
	Jaccard      float64 `json:"jaccard"`
}

type Result struct {
	Status       string  `json:"status"`
	Version      string  `json:"version,omitempty"`
	Reason       string  `json:"reason,omitempty"`
	Fingerprints int     `json:"fingerprints,omitempty"`
	Compared     int     `json:"compared"`
	Matches      []Match `json:"matches"`
}

func Read(ctx context.Context, s *store.Store, id int64, enabled bool) (Result, error) {
	entry, err := s.SubmissionFingerprint(ctx, id)
	out := Result{Status: entry.Status, Version: entry.Version, Reason: entry.Reason, Matches: []Match{}}
	if err != nil {
		return out, err
	}
	if entry.Status == "" {
		out.Status, out.Reason = "disabled", "not_scheduled"
	} else if entry.Status == "pending" && !enabled {
		out.Status, out.Reason = "disabled", "disabled"
	}
	if entry.Status != "analyzed" {
		return out, nil
	}
	out.Fingerprints = len(entry.Hashes) / 8
	peers, err := s.SimilarityPeers(ctx, entry, peerLimit)
	if err != nil {
		return out, err
	}
	for _, peer := range peers {
		other := len(peer.Hashes) / 8
		out.Compared++
		if common := overlap(entry.Hashes, peer.Hashes); common > 0 {
			out.Matches = append(out.Matches, Match{SubmissionID: peer.ID, Shared: common,
				Containment: float64(common) / float64(min(out.Fingerprints, other)),
				Jaccard:     float64(common) / float64(out.Fingerprints+other-common)})
		}
	}
	sort.Slice(out.Matches, func(i, j int) bool {
		a, b := out.Matches[i], out.Matches[j]
		if a.Containment != b.Containment {
			return a.Containment > b.Containment
		}
		if a.Jaccard != b.Jaccard {
			return a.Jaccard > b.Jaccard
		}
		return a.SubmissionID > b.SubmissionID
	})
	out.Matches = out.Matches[:min(resultLimit, len(out.Matches))]
	return out, nil
}
