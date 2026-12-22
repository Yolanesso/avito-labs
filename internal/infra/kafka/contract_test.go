//go:generate go tool mockgen -source=contract_test.go -destination=mocks_test.go -package=kafka

package kafka

import (
	"context"

	"github.com/twmb/franz-go/pkg/kgo"
)

type (
	recordHandler interface {
		Handle(context.Context, *kgo.Record) error
	}
	recordCommitter interface {
		CommitRecords(context.Context, ...*kgo.Record) error
	}
)

var (
	_ recordHandler   = (*MockrecordHandler)(nil)
	_ recordCommitter = (*MockrecordCommitter)(nil)
)
