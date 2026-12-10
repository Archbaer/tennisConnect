package moderation

import "context"

// Status is the moderation outcome stored against a photo.
type Status string

const (
	StatusPending  Status = "pending"
	StatusApproved Status = "approved"
	StatusRejected Status = "rejected"
)

// Verdict is a moderation decision plus the provider reference to keep for audits.
type Verdict struct {
	Status    Status
	Reference string
}

// Manual is the reviewer-only moderator: every photo stays pending until a
// human reviewer approves or rejects it (single-host deploy, no provider).
type Manual struct{}

// Moderate implements photos.Moderator.
func (Manual) Moderate(_ context.Context, _ []byte) (Verdict, error) {
	return Verdict{Status: StatusPending}, nil
}
