package artifacts

import "mission.local/prototype/internal/domain/mission"

type Files interface {
	Root() string
	Dir(handle string) (string, error)
	Path(parts ...string) (string, error)
	Artifacts(claim mission.Claim) string
	Write(path string, data []byte) error
}
