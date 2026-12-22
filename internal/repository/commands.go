package repository

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Yolanesso/avito-labs/internal/txmanager"
)

func (r *TripRepository) ClaimCommand(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()
	result, err := txmanager.ExecutorFromContext(ctx, r.pool).Exec(ctx,
		`INSERT INTO processed_commands (command_id, trip_id) VALUES ($1, $2)
		 ON CONFLICT (command_id) DO NOTHING`, commandID, tripID)
	if err != nil {
		return false, fmt.Errorf("claim command: %w", err)
	}
	return result.RowsAffected() == 1, nil
}
