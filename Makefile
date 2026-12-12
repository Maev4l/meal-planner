# Meal Planner — root orchestration targets.
# Target names mirror the former root package.json script names, with ':' -> '-'
# ('-' avoids Make's special treatment of ':'). The root holds no JS
# dependencies; per-package commands are delegated with `make -C` / `yarn --cwd`.

.PHONY: infra-apply infra-output \
        backend-build backend-deploy backend-test-integration \
        frontend-build frontend-sync frontend-invalidate frontend-deploy frontend-serve

# --- Infrastructure ---------------------------------------------------------

infra-apply:
	terraform -chdir=packages/infrastructure apply -auto-approve

infra-output:
	terraform -chdir=packages/infrastructure output -json > packages/web-client-v2/output.json

# --- Backend ----------------------------------------------------------------

backend-build:
	$(MAKE) -C packages/functions build

# Unit + integration tests: the Go adapters run against a throwaway local AWS Emulator
# (Docker), never against real AWS. See packages/functions/Makefile.
backend-test-integration:
	$(MAKE) -C packages/functions test-integration

# Build+package the Lambda, then apply infra so the new artifact rolls out.
backend-deploy:
	$(MAKE) -C packages/functions package
	$(MAKE) infra-apply

# --- Frontend ---------------------------------------------------------------

# `infra-output` first so the client build picks up fresh Terraform outputs.
frontend-build: infra-output
	yarn --cwd packages/web-client-v2 build

# Three passes, so a deploy never exposes a shell that points to missing assets:
#   1. new hashed assets  2. the app shell that references them  3. removal of old assets.
# The shell carries no-cache at the origin: edges then revalidate it by themselves, so a
# failed or forgotten invalidation cannot hide an update from installed PWAs for a day.
frontend-sync:
	@set -e; \
	dist=packages/web-client-v2/dist; \
	bucket=s3://$$(terraform -chdir=packages/infrastructure output -raw webclient_bucket); \
	set -x; \
	aws s3 sync $$dist/assets $$bucket/assets $(SYNC_FLAGS); \
	aws s3 sync $$dist $$bucket --exclude 'assets/*' --cache-control no-cache --delete $(SYNC_FLAGS); \
	aws s3 sync $$dist/assets $$bucket/assets --delete $(SYNC_FLAGS)

frontend-invalidate:
	aws cloudfront create-invalidation --path '/*' --distribution-id $$(terraform -chdir=packages/infrastructure output -raw cloudfront_distribution_id)

# Ordered: build -> sync -> invalidate.
frontend-deploy: frontend-build frontend-sync frontend-invalidate

frontend-serve:
	yarn --cwd packages/web-client-v2 dev
