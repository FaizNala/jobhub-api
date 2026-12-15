package migrations

import "go.laravel.com/db"

var All = []db.Migration{
	{Name: "0001_01_01_000000_create_users_table", Run: createUsersTable},
	{Name: "0001_01_01_000001_create_cache_table", Run: createCacheTable},
	{Name: "0001_01_01_000002_create_jobs_table", Run: createJobsTable},
	{Name: "2026_12_07_000001_add_auth_profile_fields_to_users_table", Run: addAuthProfileFieldsToUsersTable},
	{Name: "2026_12_07_000002_create_auth_tokens_and_oauth_accounts_tables", Run: createAuthTokensAndOAuthAccountsTables},
	{Name: "2026_12_07_000003_create_plans_subscriptions_and_wallets_tables", Run: createPlansSubscriptionsAndWalletsTables},
	{Name: "2026_12_07_000004_create_vacancies_table", Run: createVacanciesTable},
	{Name: "2026_12_07_000005_create_pipeline_items_table", Run: createPipelineItemsTable},
	{Name: "2026_12_07_000006_create_candidate_profiles_table", Run: createCandidateProfilesTable},
	{Name: "2026_12_07_000007_create_billing_ledger_and_payments_tables", Run: createBillingLedgerAndPaymentsTables},
	{Name: "2026_12_08_000008_create_ai_pricing_and_cv_audits_tables", Run: createAIPricingAndCVAuditsTables},
	{Name: "2026_12_08_000009_create_hunter_tables", Run: createHunterTables},
	{Name: "2026_12_11_000010_create_vacancy_sources_table", Run: createVacancySourcesTable},
	{Name: "2026_12_14_000011_add_ingestion_metadata_to_vacancies", Run: addIngestionMetadataToVacancies},
	{Name: "2026_12_14_000012_create_scrape_targets_table", Run: createScrapeTargetsTable},
}
