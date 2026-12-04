package message

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/bemulima/ms-go-dialog/internal/domain/repository"
	"github.com/google/uuid"
)

type projectedReadDialogs struct {
	fakeDialogs
	projection repository.PublicDialogProjection
}

func (f *projectedReadDialogs) PublicProjection(context.Context, uuid.UUID, uuid.UUID, int64) (repository.PublicDialogProjection, error) {
	return f.projection, nil
}

func TestReadThroughUsesLockedEventSequenceAndPreservesHiddenAggregateState(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	dialogID, spaceID, userID, hiddenMessage := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	dialogs := &projectedReadDialogs{
		fakeDialogs: fakeDialogs{item: domain.Dialog{
			ID: dialogID, SpaceID: spaceID, Type: domain.DialogTypeGroup, Status: domain.DialogStatusActive,
			Version: 4, MessageCount: 6, MaxMessageSequence: 6, MaxEventSequence: 12,
			LastMessageID: &hiddenMessage,
		}},
		projection: repository.PublicDialogProjection{MessageCount: 4, MaxMessageSequence: 4, MaxEventSequence: 9, UnreadCount: 4},
	}
	outbox := &fakeOutbox{}
	service := Service{
		Education: &educationGuard{},
		Spaces:    fakeSpaces{item: activeTestSpace(spaceID, userID, now)},
		Dialogs:   dialogs,
		Members:   &fakeMembers{items: map[uuid.UUID]domain.Member{userID: activeMember(dialogID, userID, 0, 6, now)}},
		Messages:  &fakeMessages{}, Outbox: outbox, Tx: fakeTx{}, Now: func() time.Time { return now },
	}
	actor := domain.Actor{UserID: userID, Role: "STUDENT"}
	if _, err := service.ReadThrough(ctx, actor, dialogID, 6); !errors.Is(err, domain.ErrInvalidReadSequence) {
		t.Fatalf("hidden message admitted: %v", err)
	}
	state, err := service.ReadThrough(ctx, actor, dialogID, 4)
	if err != nil {
		t.Fatal(err)
	}
	if state.MaxMessageSequence != 4 || state.MaxEventSequence != 13 ||
		dialogs.item.MaxMessageSequence != 6 || dialogs.item.MessageCount != 6 ||
		dialogs.item.MaxEventSequence != 13 || dialogs.item.LastMessageID == nil ||
		*dialogs.item.LastMessageID != hiddenMessage {
		t.Fatalf("visible state or stored aggregate corrupted: state=%+v dialog=%+v", state, dialogs.item)
	}
	if len(outbox.items) != 1 || outbox.items[0].EventSequence != 13 {
		t.Fatalf("event did not use the aggregate watermark: %+v", outbox.items)
	}
}
