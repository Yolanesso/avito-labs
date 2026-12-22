//go:generate go tool mockgen -source=inbox_test.go -destination=inbox_mocks_test.go -package=create_test

package create_test

import (
	"context"

	"github.com/google/uuid"
)

type inbox interface {
	ClaimCommand(context.Context, uuid.UUID, uuid.UUID) (bool, error)
}

var _ inbox = (*Mockinbox)(nil)
