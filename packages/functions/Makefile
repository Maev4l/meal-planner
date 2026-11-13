.PHONY: build build-api build-user-onboarding build-user-approval package package-api package-user-onboarding package-user-approval clean test run-api-local emulator-up emulator-down test-integration

# Build settings for AWS Lambda (ARM64)
GOOS := linux
GOARCH := arm64
LDFLAGS := -s -w

# Build all Lambda binaries
build: build-api build-user-onboarding build-user-approval

# Package all Lambda functions
package: package-api package-user-onboarding package-user-approval

# API function
build-api:
	GOOS=$(GOOS) GOARCH=$(GOARCH) go build -ldflags="$(LDFLAGS)" -o api/bin/bootstrap ./api/cmd/api

package-api: build-api
	mkdir -p api/dist
	cd api/bin && zip ../dist/bootstrap.zip bootstrap

# User Onboarding function
build-user-onboarding:
	GOOS=$(GOOS) GOARCH=$(GOARCH) go build -ldflags="$(LDFLAGS)" -o user-onboarding/bin/bootstrap ./user-onboarding/cmd

package-user-onboarding: build-user-onboarding
	mkdir -p user-onboarding/dist
	cd user-onboarding/bin && zip ../dist/bootstrap.zip bootstrap

# User Approval function
build-user-approval:
	GOOS=$(GOOS) GOARCH=$(GOARCH) go build -ldflags="$(LDFLAGS)" -o user-approval/bin/bootstrap ./user-approval/cmd

package-user-approval: build-user-approval
	mkdir -p user-approval/dist
	cd user-approval/bin && zip ../dist/bootstrap.zip bootstrap

# Remove build artifacts
clean:
	rm -rf api/bin api/dist
	rm -rf user-onboarding/bin user-onboarding/dist
	rm -rf user-approval/bin user-approval/dist

# Run tests for all functions
test:
	go test -v ./...

# --- Integration tests against AWS Emulator ----------------------------------------
#
# The adapters (DynamoDB, Cognito, SNS) are exercised against a local AWS Emulator
# container instead of real AWS, so tests need no AWS account and can never touch the
# production table. Each `test-integration` run starts a fresh emulator (state is in
# memory only) and stops it afterwards, whatever the result.

# The image is shared by all projects and built from the platform repository
# (github.com/Maev4l/platform, `aws-emulator/`): `make -C <platform>/aws-emulator update`.
# Only the container name, port and state folder below are specific to this project.
# Override PLATFORM_DIR when the platform repository is not cloned next to this one.
EMULATOR_IMAGE  := aws-emulator
PLATFORM_DIR    ?= $(abspath $(CURDIR)/../../../platform)
EMULATOR_PORT   ?= 9297
EMULATOR_NAME   := meal-planner-aws-emulator-$(EMULATOR_PORT)
# The emulator writes its per-run config, credentials and CA certificate under
# $HOME/.aws/emulator/<port>/ in the container. We mount the PARENT folder, never the
# port folder itself: the emulator restricts the port folder to mode 700 at start, and
# on Docker Desktop a host-created mount point shows up owned by root inside the
# container, so that chmod fails with "Operation not permitted". Letting the emulator
# create the port folder itself avoids it. Project-local (and gitignored) so nothing
# is written under the user's ~/.aws.
EMULATOR_HOME   := $(CURDIR)/.aws-emulator
EMULATOR_DIR    := $(EMULATOR_HOME)/$(EMULATOR_PORT)
# Same Region as the deployed stack. The emulator does not partition by Region, but
# keeping the production value means ARNs and client config look like the real thing.
EMULATOR_REGION := eu-central-1

# Environment for any process that must talk to the emulator. Real credentials are
# stripped first: environment credentials win over the credentials file, so leaving
# them set would sign requests with real keys (and AWS_ACCOUNT_ID would leak the real
# account into SDK endpoint resolution).
EMULATOR_ENV := env \
	-u AWS_ACCESS_KEY_ID -u AWS_SECRET_ACCESS_KEY -u AWS_SESSION_TOKEN \
	-u AWS_PROFILE -u AWS_DEFAULT_PROFILE -u AWS_ACCOUNT_ID \
	-u AWS_WEB_IDENTITY_TOKEN_FILE -u AWS_ROLE_ARN -u AWS_ROLE_SESSION_NAME \
	-u AWS_CONTAINER_CREDENTIALS_RELATIVE_URI -u AWS_CONTAINER_CREDENTIALS_FULL_URI \
	-u AWS_CONTAINER_AUTHORIZATION_TOKEN \
	AWS_ENDPOINT_URL=https://127.0.0.1:$(EMULATOR_PORT) \
	AWS_SHARED_CREDENTIALS_FILE=$(EMULATOR_DIR)/emulator_credentials \
	AWS_CONFIG_FILE=$(EMULATOR_DIR)/config \
	AWS_CA_BUNDLE=$(EMULATOR_DIR)/ca.pem \
	AWS_EC2_METADATA_DISABLED=true \
	AWS_REGION=$(EMULATOR_REGION) AWS_DEFAULT_REGION=$(EMULATOR_REGION)

# Start the emulator in the background and wait until it is healthy.
#  - a missing image is built from the platform repository (never rebuilt here, so
#    the build and its cleanup logic live in one place for every project)
#  - published on 127.0.0.1 only: never reachable from the network
#  - telemetry off: this is a test harness, nothing should phone home
#  - idle timeout: a forgotten emulator does not linger forever
#  - no --rm: if the emulator dies at start, its logs must still be readable below
emulator-up:
	@docker image inspect $(EMULATOR_IMAGE) >/dev/null 2>&1 || { \
		[ -f "$(PLATFORM_DIR)/aws-emulator/Makefile" ] || { \
			echo "Image '$(EMULATOR_IMAGE)' not found, and no platform repository at $(PLATFORM_DIR)."; \
			echo "Clone github.com/Maev4l/platform there (or pass PLATFORM_DIR=...)."; exit 1; }; \
		$(MAKE) --no-print-directory -C "$(PLATFORM_DIR)/aws-emulator" build; }
	@mkdir -p $(EMULATOR_HOME)
	@docker rm -f $(EMULATOR_NAME) >/dev/null 2>&1 || true
	@docker network create aws-emulator >/dev/null 2>&1 || true
	@docker run -d --name $(EMULATOR_NAME) --network aws-emulator \
		--cap-drop ALL --security-opt no-new-privileges --read-only \
		-e EMULATOR_TELEMETRY=off \
		-p 127.0.0.1:$(EMULATOR_PORT):$(EMULATOR_PORT) \
		-v "$(EMULATOR_HOME):/home/emulator/.aws/emulator" \
		$(EMULATOR_IMAGE) -p $(EMULATOR_PORT) --idle-timeout 1800 >/dev/null
	@for i in $$(seq 30); do \
		curl -sf --cacert $(EMULATOR_DIR)/ca.pem https://127.0.0.1:$(EMULATOR_PORT)/__admin/health >/dev/null 2>&1 \
			&& echo "AWS Emulator ready on 127.0.0.1:$(EMULATOR_PORT)" && exit 0; \
		sleep 1; \
	done; \
	echo "AWS Emulator did not become healthy:"; docker logs $(EMULATOR_NAME) 2>&1 | tail -20; \
	docker rm -f $(EMULATOR_NAME) >/dev/null 2>&1; exit 1

# Stop the emulator (SIGTERM: it deletes its per-run files and drops all state), then
# remove the container.
emulator-down:
	@docker stop $(EMULATOR_NAME) >/dev/null 2>&1 || true
	@docker rm $(EMULATOR_NAME) >/dev/null 2>&1 || true

# Run unit + integration tests (build tag `integration`) against a fresh emulator.
test-integration: emulator-up
	@$(EMULATOR_ENV) go test -tags integration -count=1 ./... ; \
	status=$$?; $(MAKE) --no-print-directory emulator-down; exit $$status

# Run the API lambda locally as a plain HTTP server (Web Adapter mode).
# Requires AWS credentials in the environment (e.g. `aws sso login`)
# and env vars sourced from api/.env.local (gitignored).
run-api-local:
	@set -a && . ./api/.env.local && set +a && go run ./api/cmd/api
