package vault

import "mission.local/prototype/internal/domain/mission"

type Files interface {
	VaultPath() string
	Dir(handle string) (string, error)
	Path(parts ...string) (string, error)
	Artifacts(claim mission.Claim) string
	Write(path string, data []byte) error
}

type Repos interface {
	Repo(slug string) (mission.Repo, error)
	Repos() ([]mission.Repo, error)
	AddRepo(slug, checkout, remote string, settings ...mission.TrackerSettings) (mission.Repo, error)
}
