package main

import (
	"context"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/blob"
)

type evidenceFile struct {
	Hash string `json:"hash"`
	Path string `json:"path"`
}

func cmdEvidence(a Args, s *app) (any, error) {
	hash := a.At(1)
	sha := strings.TrimPrefix(hash, "sha256:")
	if !blob.ValidSHA(sha) || len(a.Pos) != 2 {
		return nil, mission.Problem("usage", "evidence takes one hash: mission evidence sha256:HEX")
	}
	if s.Store.Blobs == nil {
		return nil, mission.Problem("bus_unavailable", "evidence is kept in the bus blob store; set MISSION_BUS")
	}
	p, err := s.Store.Blobs.Path(context.Background(), sha)
	if err != nil {
		return nil, mission.Problem("not_found", "no evidence %s on the bus: %v", hash, err)
	}
	return evidenceFile{Hash: "sha256:" + sha, Path: p}, nil
}
