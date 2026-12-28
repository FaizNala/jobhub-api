package actions

import (
	"testing"

	"app/app/ai"
	"app/models"
)

func TestShapeLiveScoutQueryStripsNoiseAndLocation(t *testing.T) {
	cases := []struct {
		name   string
		intent ai.HunterIntent
		want   string
	}{
		{
			name:   "remote golang developer",
			intent: ai.HunterIntent{Keywords: []string{"remote", "golang", "developer"}, WorkplaceType: models.WorkplaceRemote},
			want:   "golang developer",
		},
		{
			name:   "lowongan data analyst",
			intent: ai.HunterIntent{Keywords: []string{"lowongan data analyst"}},
			want:   "data analyst",
		},
		{
			name:   "senior frontend engineer react",
			intent: ai.HunterIntent{Keywords: []string{"senior frontend engineer react"}},
			want:   "frontend engineer react",
		},
		{
			name:   "ui/ux designer",
			intent: ai.HunterIntent{Keywords: []string{"ui/ux", "designer"}},
			want:   "ui ux designer",
		},
		{
			name:   "sales executive surabaya",
			intent: ai.HunterIntent{Keywords: []string{"sales", "executive", "surabaya"}, Location: "Surabaya"},
			want:   "sales executive",
		},
		{
			name:   "staff admin hrd",
			intent: ai.HunterIntent{Keywords: []string{"staff admin hrd"}},
			want:   "staff admin hrd",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shapeLiveScoutQuery(tc.intent); got != tc.want {
				t.Fatalf("shapeLiveScoutQuery(%+v) = %q, want %q", tc.intent, got, tc.want)
			}
		})
	}
}

func TestCityExtractionAndWordBoundaryToken(t *testing.T) {
	if got := extractSpecificCity("Indonesia"); got != "" {
		t.Fatalf("expected country-level Indonesia to return empty city, got %q", got)
	}
	if got := extractSpecificCity("Surabaya, Indonesia"); got != "surabaya" {
		t.Fatalf("expected surabaya, got %q", got)
	}
	if got := extractSpecificCity("Kota Jogja"); got != "yogyakarta" {
		t.Fatalf("expected yogyakarta for Kota Jogja, got %q", got)
	}
	if got := extractSpecificCity("Tangsel"); got != "tangerang selatan" {
		t.Fatalf("expected tangerang selatan for Tangsel, got %q", got)
	}
	if got := extractSpecificCity("South Jakarta"); got != "jakarta selatan" {
		t.Fatalf("expected jakarta selatan for South Jakarta, got %q", got)
	}
	if got := extractSpecificCity("Remote / Worldwide"); got != "" {
		t.Fatalf("expected empty city for Remote / Worldwide, got %q", got)
	}
	if got := extractSpecificCity("Remote (Global)"); got != "" {
		t.Fatalf("expected empty city for Remote (Global), got %q", got)
	}
	if !isGlobalRemoteLocation("Anywhere") || !isGlobalRemoteLocation("Remote / Worldwide") || !isGlobalRemoteLocation("Remote / Flexible") || !isGlobalRemoteLocation("Remote (Global)") {
		t.Fatal("expected global remote location phrases recognized")
	}
	if !locationMatchesCity("south jakarta, indonesia", "jakarta selatan") {
		t.Fatal("expected South Jakarta to match canonical jakarta selatan")
	}
	if containsToken("good vibes manager", "go") {
		t.Fatal("expected short token 'go' not to match 'good'")
	}
	if !containsToken("senior go engineer", "go") {
		t.Fatal("expected short token 'go' to match standalone token")
	}
}
