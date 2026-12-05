package migrations

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
)

const (
	// CreditUnitsPerCredit defines the fixed-point credit unit scale (1 credit = 1000 units).
	CreditUnitsPerCredit int64 = 1000

	// EmbeddingDim is the vector dimension for job and resume embeddings.
	// TODO: samakan EmbeddingDim dengan dimensi model embedding yang akhirnya dipilih.
	EmbeddingDim = 1024
)

var All = []db.Migration{
	{Name: "0001_01_01_000001_create_cache_table", Run: createCacheTable},
	{Name: "2026_12_05_065728_enable_postgres_extensions", Run: enablePostgresExtensions},
	{Name: "2026_12_05_065745_create_users_table", Run: createUsersTable},
	{Name: "2026_12_05_065746_create_auth_identities_table", Run: createAuthIdentitiesTable},
	{Name: "2026_12_05_065750_create_sessions_table", Run: createSessionsTable},
	{Name: "2026_12_05_065748_create_preferences_table", Run: createPreferencesTable},
	{Name: "2026_12_05_065749_create_companies_table", Run: createCompaniesTable},
	{Name: "2026_12_05_065751_create_jobs_table", Run: createJobsTable},
	{Name: "2026_12_05_065752_create_resumes_table", Run: createResumesTable},
	{Name: "2026_12_05_065753_create_job_matches_table", Run: createJobMatchesTable},
	{Name: "2026_12_05_065754_create_applications_table", Run: createApplicationsTable},
	{Name: "2026_12_05_065755_create_application_events_table", Run: createApplicationEventsTable},
	{Name: "2026_12_05_065756_create_ai_models_table", Run: createAiModelsTable},
	{Name: "2026_12_05_065757_create_ai_model_rates_table", Run: createAiModelRatesTable},
	{Name: "2026_12_05_065758_create_ai_feature_configs_table", Run: createAiFeatureConfigsTable},
	{Name: "2026_12_05_065759_create_conversations_table", Run: createConversationsTable},
	{Name: "2026_12_05_065760_create_messages_table", Run: createMessagesTable},
	{Name: "2026_12_05_065761_create_tool_runs_table", Run: createToolRunsTable},
	{Name: "2026_12_05_065762_create_integrations_table", Run: createIntegrationsTable},
	{Name: "2026_12_05_065763_create_email_signals_table", Run: createEmailSignalsTable},
	{Name: "2026_12_05_065764_create_credit_accounts_table", Run: createCreditAccountsTable},
	{Name: "2026_12_05_065765_create_credit_ledger_table", Run: createCreditLedgerTable},
	{Name: "2026_12_05_065766_create_llm_usage_table", Run: createLlmUsageTable},
	{Name: "2026_12_05_065767_create_credit_holds_table", Run: createCreditHoldsTable},
	{Name: "2026_12_05_065768_create_deck_quota_table", Run: createDeckQuotaTable},
	{Name: "2026_12_05_065769_create_notifications_table", Run: createNotificationsTable},
	{Name: "2026_12_05_075001_create_login_codes_table", Run: createLoginCodesTable},
	{Name: "2026_12_05_075002_add_acted_at_to_job_matches_table", Run: addActedAtToJobMatchesTable},
}

// setTimestamptz converts Blueprint timestamp columns (which emit timestamp without
// time zone on PostgreSQL) to timestamptz as required by the schema specification.
func setTimestamptz(ctx context.Context, table string, columns ...string) error {
	if len(columns) == 0 {
		return nil
	}

	clauses := make([]string, len(columns))
	for i, col := range columns {
		clauses[i] = fmt.Sprintf(`ALTER COLUMN %q TYPE timestamptz USING %q AT TIME ZONE 'UTC'`, col, col)
	}

	query := fmt.Sprintf(`ALTER TABLE %q %s`, table, strings.Join(clauses, ", "))
	_, err := db.Exec(ctx, query)

	return err
}
