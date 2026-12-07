//go:build integration

package repository_test

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Yolanesso/avito-labs/internal/repository"
	"github.com/Yolanesso/avito-labs/internal/txmanager"
	"github.com/Yolanesso/avito-labs/internal/usecase/trip/create"
)

func TestConcurrentInboxAndRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repo, tx := repository.NewTripRepository(pool, 3*time.Second), txmanager.New(pool)
	u := create.New(repo, tx, nil)
	input := create.Input{UserID: uuid.New(), DriverID: uuid.New(), Price: 1450}
	commandID := uuid.New()
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := pool.Exec(cleanup, "DELETE FROM trips WHERE user_id = $1", input.UserID); err != nil {
			t.Error(err)
		}
	}()
	var wg sync.WaitGroup
	duplicates := make(chan bool, 2)
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			_, duplicate, err := u.RunCommand(ctx, input, commandID, repo)
			duplicates <- duplicate
			errs <- err
		})
	}
	wg.Wait()
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if a, b := <-duplicates, <-duplicates; a == b {
		t.Fatal("expected one creation and one duplicate")
	}
	failedCommand := uuid.New()
	_, _, err = u.RunCommand(ctx, input, failedCommand, repo) // same busy driver: inbox claim must roll back
	if err == nil {
		t.Fatal("expected driver conflict")
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM processed_commands WHERE command_id=$1", failedCommand).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed command claim was committed", err)
	}
	rollback := errors.New("force rollback")
	err = tx.Do(ctx, func(ctx context.Context) error {
		if _, err := repo.ClaimCommand(ctx, uuid.New(), uuid.New()); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
}
