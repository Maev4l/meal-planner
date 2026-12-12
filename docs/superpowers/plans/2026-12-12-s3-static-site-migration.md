# terraform-modules v2.0.1 + s3-static-site Migration Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Upgrade every shared module to `v2.0.1` and replace the hand-written web client hosting (S3 + CloudFront + DNS) with the `s3-static-site` module, without recreating the bucket, the distribution or the DNS records.

**Architecture:** One `module "webclient"` adopts the live resources through `moved` blocks. Two applies are needed: the first switches the distribution to the module's new function / headers policy / OAC, the second deletes the old ones, then unused.

**Tech Stack:** Terraform >= 1.10, AWS provider `~> 6.0`, `github.com/Maev4l/terraform-modules` v2.0.1.

**Spec:** none; the decisions below stand in for it. They were checked with a read-only dry run against the real state on 2026-12-12.

## Decisions

| Topic | Decision | Why |
|---|---|---|
| Bucket, distribution, public access block, bucket policy, A/AAAA records | Moved in state | Same physical names, so Terraform updates in place |
| SPA function, `no-cache` policy, OAC | New ones created, **not** moved | The module gives them different names; moving them could force a replacement while the distribution still uses them |
| Old ones | Deleted by a second apply | Terraform destroys a removed resource *before* updating its former user (checked with a local test); CloudFront refuses to delete something in use |
| API origin key | `api-gateway` | Keeps the current origin id |
| Access-log source ARN | Built from `distribution_id` | The module has no ARN output; the string is identical, so log delivery does not change |

**Intended behavior changes:**

1. Error responses under `/assets/*` lose the one-year `immutable` header. Today a missing asset returns `403` with `max-age=31536000, immutable`.
2. IPv6 is turned on. The AAAA record exists today but resolves to nothing. Client IPs in the access logs can then be IPv6.
3. `/sw.js` loses its own uncached behavior and is cached at the edge like `index.html` (up to 24 h). Browsers still get `no-cache`, and `make frontend-deploy` invalidates `/*`. A deploy that skips `frontend-invalidate` would therefore serve an old `sw.js`.

## Global Constraints

- Module ref: exactly `?ref=v2.0.1` everywhere.
- The plan must never show a destroy or replacement of `aws_s3_bucket`, `aws_cloudfront_distribution` or `aws_route53_record`. If it does, stop.
- Do not use `make infra-apply` here (it auto-approves). Apply only a saved, reviewed plan file, and only after the owner approves that apply.
- No frontend deploy while this is in progress.
- Work on `main`; Conventional Commits; English comments that explain WHY and never mention this plan.

## Review Focus

Each is checked by the smoke script or a named step in Task 2.

- API errors must stay JSON, not become `index.html`: unauthenticated `/api/groups` → 401 JSON.
- Cold-loaded deep link `/invite/ABC` → 200 HTML.
- Missing asset → 403 without `immutable`.
- Signed-in reads and writes still work (the `Authorization` header and write methods reach the API).
- Access logs keep arriving; delivery failures are silent.

## Smoke script

Save as `smoke.sh` in a temporary folder outside the repository.

```bash
#!/usr/bin/env bash
# Usage: smoke.sh   (exits 1 if any check fails)
B=https://meal-planner.isnan.eu; fail=0
check() { # path, status, regex that must match, regex that must not match
  h=$(curl -s -o /dev/null -D - "$B$1" | tr -d '\r')
  if grep -q "^HTTP/2 $2" <<<"$h" && grep -qiE "$3" <<<"$h" && ! grep -qiE "$4" <<<"$h"
  then echo "ok   $1"; else echo "FAIL $1"; echo "$h"; fail=1; fi
}
asset=$(curl -s $B/ | grep -oE '/assets/[^"]+\.js' | head -1)
check /               200 'cache-control: no-cache' 'immutable'
check /invite/ABC     200 'content-type: text/html' 'immutable'
check /sw.js          200 'cache-control: no-cache' 'immutable'
check "$asset"        200 'cache-control: public, max-age=31536000, immutable' 'no-cache'
check /assets/nope.js 403 'content-type: application/xml' 'immutable'
check /api/groups     401 'content-type: application/json' 'text/html'
[ -n "$(dig +short AAAA meal-planner.isnan.eu @ns-421.awsdns-52.com)" ] && echo "ok   AAAA" || { echo "FAIL AAAA"; fail=1; }
exit $fail
```

---

### Task 1: Commit the module upgrade

**Files:**
- Modify: `packages/infrastructure/functions.tf` (six `?ref=` values, already changed in the working tree)

- [ ] **Step 1: Confirm it changes nothing**

Run: `terraform -chdir=packages/infrastructure init -input=false && terraform -chdir=packages/infrastructure plan`
Expected: `No changes. Your infrastructure matches the configuration.` If not, stop: existing drift must not be mixed into the migration.

- [ ] **Step 2: Commit**

```bash
git add packages/infrastructure/functions.tf
git commit -m "build(infra): upgrade terraform-modules to v2.0.1"
```

### Task 2: Switch hosting to the module

**Files:**
- Rewrite: `packages/infrastructure/webclient.tf` (module + `moved` blocks)
- Modify: `cloudfront.tf`, `route53.tf`, `outputs.tf`, `logs.tf` in the same folder

**Interfaces:**
- Consumes: `module.api_trigger.api_domain_name`, `module.api_trigger.stage_path`
- Produces: `module.webclient.distribution_id`, `module.webclient.bucket_name`. Terraform output names stay the same, so the Makefile does not change.

- [ ] **Step 1: Run the smoke script before any change**

Expected: exactly two failures, `/assets/nope.js` and `AAAA`. Everything else is `ok`.

- [ ] **Step 2: Replace the content of `webclient.tf`**

```hcl
module "webclient" {
  source = "github.com/Maev4l/terraform-modules//modules/s3-static-site?ref=v2.0.1"

  site_name = "meal-planner-web-client"

  # "function", not "error_response": an error mapping is distribution-wide and would
  # turn API errors (e.g. an expired invite) into a 200 index.html.
  spa_routing       = "function"
  pwa_cache_headers = true

  additional_origins = {
    api-gateway = {
      domain_name = module.api_trigger.api_domain_name
      origin_path = module.api_trigger.stage_path
    }
  }

  ordered_behaviors = [{ path_pattern = "/api/*", target_origin = "api-gateway" }]

  custom_domain = {
    domain_name     = "meal-planner.isnan.eu"
    hosted_zone_id  = data.aws_route53_zone.isnan.zone_id
    certificate_arn = data.aws_acm_certificate.wildcard_isnan.arn
  }
}
```

Add one `moved` block per row:

| `from` | `to` (prefix `module.webclient.`) |
|---|---|
| `aws_s3_bucket.webclient` | `aws_s3_bucket.this` |
| `aws_s3_bucket_public_access_block.webclient` | `aws_s3_bucket_public_access_block.this` |
| `aws_s3_bucket_policy.webclient` | `aws_s3_bucket_policy.this` |
| `aws_cloudfront_distribution.main` | `aws_cloudfront_distribution.this` |
| `aws_route53_record.meal_planner_ipv4` | `aws_route53_record.this[0]` |
| `aws_route53_record.meal_planner_ipv6` | `aws_route53_record.ipv6[0]` |

- [ ] **Step 3: Remove what the module replaces**

- `cloudfront.tf`: delete `aws_cloudfront_distribution.main` and the three `data` blocks. **Keep** `spa_router`, both `aws_cloudfront_response_headers_policy` resources and the OAC, with a comment saying they stay until the distribution has stopped using them, because Terraform would otherwise try to delete them first.
- `route53.tf`: delete `meal_planner_ipv4` and `meal_planner_ipv6`.

- [ ] **Step 4: Rewire the references**

- `outputs.tf`: `cloudfront_distribution_id` = `module.webclient.distribution_id`; `webclient_bucket` = `module.webclient.bucket_name`.
- `logs.tf`: `resource_arn = "arn:aws:cloudfront::${local.account_id}:distribution/${module.webclient.distribution_id}"`, with a comment: the module exposes no ARN, and a different string would replace the log source.

- [ ] **Step 5: Format, validate and save the plan**

```bash
terraform -chdir=packages/infrastructure fmt -check
terraform -chdir=packages/infrastructure init -input=false
terraform -chdir=packages/infrastructure validate
terraform -chdir=packages/infrastructure plan -out=migrate.tfplan
```

Expected: `Plan: 4 to add, 2 to change, 0 to destroy.`
- Add: `immutable_assets[0]`, `spa_rewrite[0]`, the OAC, `no_cache[0]`
- Change: the distribution (`E9CM8RXISGJO8`) and the bucket policy
- No `aws_cloudwatch_log_delivery*` resource listed

Anything else: stop. The distribution diff looks larger than it is, because the provider compares behaviors by position.

- [ ] **Step 6: Get the owner's approval, then apply that file**

Run: `terraform -chdir=packages/infrastructure apply migrate.tfplan && rm packages/infrastructure/migrate.tfplan`
Expected: `4 added, 2 changed, 0 destroyed`, after a few minutes of CloudFront deployment.

- [ ] **Step 7: Clear old edge copies and verify**

Run `make frontend-invalidate`, wait for it to complete, then run the smoke script.
Expected: every line `ok`. `AAAA` can lag a few minutes because of DNS caching.

- [ ] **Step 8: Check by hand, signed in**

Open the installed PWA: the week loads, and changing a meal survives a reload.

- [ ] **Step 9: Check the access logs**

Run: `aws s3 ls --recursive s3://$(terraform -chdir=packages/infrastructure output -raw cloudfront_logs_bucket)/raw/app/ | sort | tail -3`
Expected: an object newer than the apply. Delivery can take an hour or more; do not start Task 3 before seeing one.

- [ ] **Step 10: Commit**

```bash
git add packages/infrastructure
git commit -m "refactor(infra): host the web client with the s3-static-site module"
```

**Rollback (before Task 3), with the owner's approval:**

1. Restore the five files to their Task 1 version and add the six `moved` blocks with `from` and `to` swapped.
2. `terraform state rm` the module's four new resources (both functions, the headers policy, the OAC). Otherwise Terraform tries to delete them before it updates the distribution, and fails on every run.
3. Save a plan, check it only updates the distribution and the bucket policy, and apply it.
4. Delete those four resources by hand (`aws cloudfront delete-*`), then remove the `moved` blocks.

### Task 3: Delete the leftovers and update the docs

**Files:**
- Delete: `packages/infrastructure/cloudfront.tf`, `packages/infrastructure/spa-router.js`
- Modify: `packages/infrastructure/webclient.tf` (drop the `moved` blocks, already applied to the only state)
- Modify: `.claude/rules/backend.md`, `docs/infrastructure/cloudfront-access-logs.md`

- [ ] **Step 1: Delete the two files and the six `moved` blocks**

- [ ] **Step 2: Save the plan**

Run: `terraform -chdir=packages/infrastructure plan -out=cleanup.tfplan`
Expected: `Plan: 0 to add, 0 to change, 4 to destroy.`, exactly `aws_cloudfront_function.spa_router`, `aws_cloudfront_response_headers_policy.webclient_no_cache`, `aws_cloudfront_response_headers_policy.webclient_immutable`, `aws_cloudfront_origin_access_control.webclient`.

- [ ] **Step 3: Get the owner's approval, then apply that file**

Run: `terraform -chdir=packages/infrastructure apply cleanup.tfplan && rm packages/infrastructure/cleanup.tfplan`
Then run `plan` again (expected: `No changes.`) and the smoke script (expected: all `ok`).

- [ ] **Step 4: Update the docs**

- `backend.md`, Infrastructure: hosting comes from `s3-static-site` (`webclient.tf`); `/api/*` is an additional origin.
- `backend.md`, Cache-Control: the app shell, `/sw.js` included, gets `no-cache` from the module's headers policy; `/assets/*` gets `immutable` from a viewer-response function, on 2xx only; `/sw.js` is cached at the edge, so every deploy must invalidate `/*`.
- `cloudfront-access-logs.md`: replace `aws_cloudfront_distribution.main` with `module.webclient`, and note that the ARN is built from the distribution id.

- [ ] **Step 5: Commit**

```bash
git add -A packages/infrastructure .claude/rules/backend.md docs/infrastructure/cloudfront-access-logs.md
git commit -m "refactor(infra): remove the superseded cloudfront resources"
```
