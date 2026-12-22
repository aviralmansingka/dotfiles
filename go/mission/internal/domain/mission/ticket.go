package mission

type Ticket struct {
	Tracker   string `yaml:"tracker" json:"tracker"`
	ID        string `yaml:"id" json:"id"`
	URL       string `yaml:"url" json:"url"`
	BlockHash string `yaml:"block_hash" json:"block_hash"`
	Adopted   bool   `yaml:"adopted,omitempty" json:"adopted,omitempty"`
}

type PendingSync struct {
	ID       string `yaml:"id"`
	Kind     string `yaml:"kind"`
	Step     string `yaml:"step,omitempty"`
	Attempt  string `yaml:"attempt,omitempty"`
	Commit   string `yaml:"commit,omitempty"`
	Decision int    `yaml:"decision,omitempty"`
}
