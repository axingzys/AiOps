package asset

import "time"

// TerminalHostKey is a host identity explicitly trusted by an authorized SSH
// user. This is separate from login credentials and never contains a secret.
type TerminalHostKey struct {
	HostID      uint      `gorm:"primaryKey;autoIncrement:false" json:"hostId"`
	Address     string    `gorm:"type:varchar(255);not null" json:"address"`
	PublicKey   string    `gorm:"type:text;not null" json:"-"`
	Fingerprint string    `gorm:"type:varchar(100);not null" json:"fingerprint"`
	TrustedBy   uint      `gorm:"not null" json:"trustedBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

func (TerminalHostKey) TableName() string { return "ssh_terminal_host_keys" }
