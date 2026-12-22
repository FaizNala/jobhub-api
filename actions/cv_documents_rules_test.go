package actions

import (
	"errors"
	"testing"

	"go.laravel.com/db"

	"app/models"
)

func TestEnforceTailoredEntityLockHandlesLegacyDuplicateIDs(t *testing.T) {
	src := &models.CVDocument{
		Experiences: db.NewJSON([]models.WorkExperience{
			{ID: "ai-exp-2", Company: "Acme", Role: "Engineer", Period: "2024"},
			{ID: "ai-exp-2", Company: "Beta", Role: "Analyst", Period: "2023"},
		}),
	}

	deduped := []models.WorkExperience{
		{ID: "ai-exp-2", Company: "Acme", Role: "Engineer", Period: "2024"},
		{ID: "exp-1", Company: "Beta", Role: "Analyst", Period: "2023"},
	}
	if err := enforceTailoredEntityLock(src, UpdateCVDocumentInput{Experiences: &deduped}); err != nil {
		t.Fatalf("expected deduplicated legacy entry to pass entity lock, got %v", err)
	}

	invented := append(append([]models.WorkExperience(nil), deduped...), models.WorkExperience{
		ID: "exp-new", Company: "FakeCorp", Role: "CEO", Period: "2025",
	})
	if err := enforceTailoredEntityLock(src, UpdateCVDocumentInput{Experiences: &invented}); !errors.Is(err, ErrTailoredCVEntityLock) {
		t.Fatalf("expected invented entry rejected with ErrTailoredCVEntityLock, got %v", err)
	}
}
