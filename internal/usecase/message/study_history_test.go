package message

import (
	"github.com/bemulima/ms-go-dialog/internal/domain"
	"github.com/google/uuid"
	"testing"
)

func TestTCI14RestrictedHistory(t *testing.T) {
	id := uuid.New()
	user := domain.Message{AuthorType: domain.MessageAuthorUser, Status: domain.MessageStatusActive}
	question := user
	question.LearningActionID = &id
	answer := domain.Message{AuthorType: domain.MessageAuthorPersonalTeacher, Status: domain.MessageStatusActive}
	if got := generalHistory([]domain.Message{user, question, answer, user}); len(got) != 1 {
		t.Fatal("restricted history")
	}
	if got := generalHistory([]domain.Message{user, answer, user}); len(got) != 3 {
		t.Fatal("lost public history")
	}
}
