package mission

type Ticket struct {
	Tracker   string `yaml:"tracker" json:"tracker"`
	ID        string `yaml:"id" json:"id"`
	URL       string `yaml:"url" json:"url"`
	BlockHash string `yaml:"block_hash" json:"block_hash"`
	SpecHash  string `yaml:"spec_hash,omitempty" json:"spec_hash,omitempty"`
	Adopted   bool   `yaml:"adopted,omitempty" json:"adopted,omitempty"`
	Project   string `yaml:"project,omitempty" json:"project,omitempty"`

	Conflict *SpecConflict `yaml:"spec_conflict,omitempty" json:"spec_conflict,omitempty"`
}

type SpecConflict struct {
	Mission string       `yaml:"mission_hash" json:"mission_hash"`
	Tracker string       `yaml:"tracker_hash" json:"tracker_hash"`
	At      string       `yaml:"at" json:"at"`
	Changes []SpecChange `yaml:"changes" json:"changes"`
}

type SpecChange struct {
	Part    string `yaml:"part" json:"part"`
	Mission string `yaml:"mission" json:"mission"`
	Tracker string `yaml:"tracker" json:"tracker"`
}

type PendingSync struct {
	ID       string `yaml:"id"`
	Kind     string `yaml:"kind"`
	Step     string `yaml:"step,omitempty"`
	Attempt  string `yaml:"attempt,omitempty"`
	Commit   string `yaml:"commit,omitempty"`
	Decision int    `yaml:"decision,omitempty"`
}
