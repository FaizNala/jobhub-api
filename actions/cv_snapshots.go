package actions

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

func CreateOrReuseCVSnapshot(ctx context.Context, user *models.User, doc *models.CVDocument) (*models.CVSnapshot, error) {
	if user == nil || doc == nil {
		return nil, fmt.Errorf("cannot snapshot empty cv document")
	}

	profile, err := model.Query[models.CandidateProfile]().
		WhereEq("user_id", user.ID).
		First(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, fmt.Errorf("load profile for cv snapshot: %w", err)
	}

	fullName := cmp.Or(profile.FullName, user.Name)
	contact := models.ContactInfo{
		Email:    user.Email,
		Location: profile.Location,
	}
	if profile.Contact != nil {
		contact = profile.Contact.V
		if contact.Email == "" {
			contact.Email = user.Email
		}
		if contact.Location == "" {
			contact.Location = profile.Location
		}
	}
	if doc.ContactOverride != nil {
		ov := doc.ContactOverride.V
		if ov.Email != nil && strings.TrimSpace(*ov.Email) != "" {
			contact.Email = strings.TrimSpace(*ov.Email)
		}
		if ov.Phone != nil && strings.TrimSpace(*ov.Phone) != "" {
			phone := strings.TrimSpace(*ov.Phone)
			contact.Phone = &phone
		}
		if ov.Location != nil && strings.TrimSpace(*ov.Location) != "" {
			contact.Location = strings.TrimSpace(*ov.Location)
		}
		if ov.Portfolio != nil && strings.TrimSpace(*ov.Portfolio) != "" {
			portfolio := strings.TrimSpace(*ov.Portfolio)
			contact.Portfolio = &portfolio
		}
		if ov.GitHub != nil && strings.TrimSpace(*ov.GitHub) != "" {
			github := strings.TrimSpace(*ov.GitHub)
			contact.GitHub = &github
		}
		if ov.LinkedIn != nil && strings.TrimSpace(*ov.LinkedIn) != "" {
			linkedin := strings.TrimSpace(*ov.LinkedIn)
			contact.LinkedIn = &linkedin
		}
		if ov.ShowGitHub != nil && !*ov.ShowGitHub {
			contact.GitHub = nil
		}
		if ov.ShowPortfolio != nil && !*ov.ShowPortfolio {
			contact.Portfolio = nil
		}
	}

	payload := models.CVSnapshotPayload{
		FullName:       fullName,
		Location:       profile.Location,
		Contact:        contact,
		Title:          doc.Title,
		TargetRole:     doc.TargetRole,
		Seniority:      doc.Seniority,
		TemplateID:     cmp.Or(doc.TemplateID, models.TemplateClassicATS),
		Headline:       doc.Headline,
		Summary:        doc.Summary,
		Skills:         nonNilSlice(doc.Skills.V),
		HardSkills:     nonNilSlice(doc.HardSkills.V),
		SoftSkills:     nonNilSlice(doc.SoftSkills.V),
		Experiences:    nonNilSlice(doc.Experiences.V),
		Projects:       nonNilSlice(doc.Projects.V),
		Organizations:  nonNilSlice(doc.Organizations.V),
		Education:      nonNilSlice(doc.Education.V),
		Certifications: nonNilSlice(doc.Certifications.V),
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal cv snapshot payload: %w", err)
	}
	sum := sha256.Sum256(raw)
	contentHash := hex.EncodeToString(sum[:])

	existing, findErr := model.Query[models.CVSnapshot]().
		WhereEq("user_id", user.ID).
		WhereEq("content_hash", contentHash).
		First(ctx)
	if findErr == nil {
		return &existing, nil
	}
	if !db.IsNotFound(findErr) {
		return nil, fmt.Errorf("lookup existing cv snapshot: %w", findErr)
	}

	docID := doc.ID
	snap := models.CVSnapshot{
		UserID:       user.ID,
		CVDocumentID: &docID,
		CVVersion:    doc.Version,
		Title:        doc.Title,
		TemplateID:   payload.TemplateID,
		ContentHash:  contentHash,
		Snapshot:     db.NewJSON(payload),
	}
	if createErr := model.Create(ctx, &snap); createErr != nil {
		if db.IsUniqueViolation(createErr) {
			reloaded, rErr := model.Query[models.CVSnapshot]().
				WhereEq("user_id", user.ID).
				WhereEq("content_hash", contentHash).
				First(ctx)
			if rErr == nil {
				return &reloaded, nil
			}
		}
		return nil, fmt.Errorf("create cv snapshot: %w", createErr)
	}
	return &snap, nil
}

func FindOwnedCVSnapshot(ctx context.Context, user *models.User, snapshotID int64) (models.CVSnapshot, error) {
	snap, err := model.Find[models.CVSnapshot](ctx, snapshotID)
	if err != nil {
		return models.CVSnapshot{}, err
	}
	if authErr := models.ViewCVSnapshot(&snap)(user); authErr != nil {
		return models.CVSnapshot{}, authErr
	}
	return snap, nil
}
