package missions

import "mission.local/prototype/internal/domain/mission"

type Registry interface {
	Repo(slug string) (mission.Repo, error)
	Repos() ([]mission.Repo, error)
	AddRepo(slug, checkout, remote string, settings ...mission.TrackerSettings) (mission.Repo, error)
}
