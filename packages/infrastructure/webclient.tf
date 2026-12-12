# Web client hosting: private S3 bucket, CloudFront distribution and DNS records.
# The API shares the domain (/api/*), so the client calls it same-origin.

module "webclient" {
  source = "github.com/Maev4l/terraform-modules//modules/s3-static-site?ref=v2.0.1"

  site_name = "meal-planner-web-client"

  # "function", not "error_response": an error mapping is distribution-wide and would
  # turn API errors (e.g. a 404 from an expired invite) into a 200 index.html, which
  # breaks the frontend's ApiError handling.
  spa_routing = "function"

  # The PWA app shell uses stable filenames: a stale copy would be installed as a "new"
  # service worker and the update banner would nag without any deploy.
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

# The module adopts the live resources instead of recreating them: a new bucket or
# distribution would mean downtime.
moved {
  from = aws_s3_bucket.webclient
  to   = module.webclient.aws_s3_bucket.this
}

moved {
  from = aws_s3_bucket_public_access_block.webclient
  to   = module.webclient.aws_s3_bucket_public_access_block.this
}

moved {
  from = aws_s3_bucket_policy.webclient
  to   = module.webclient.aws_s3_bucket_policy.this
}

moved {
  from = aws_cloudfront_distribution.main
  to   = module.webclient.aws_cloudfront_distribution.this
}

moved {
  from = aws_route53_record.meal_planner_ipv4
  to   = module.webclient.aws_route53_record.this[0]
}

moved {
  from = aws_route53_record.meal_planner_ipv6
  to   = module.webclient.aws_route53_record.ipv6[0]
}
