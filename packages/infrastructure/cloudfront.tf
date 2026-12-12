# Superseded by module.webclient, kept only until the distribution has stopped using
# them: Terraform deletes a removed resource BEFORE updating its former user, and
# CloudFront refuses to delete a function, policy or OAC that is still in use.

resource "aws_cloudfront_response_headers_policy" "webclient_no_cache" {
  name = "meal-planner-webclient-no-cache"
  custom_headers_config {
    items {
      header   = "Cache-Control"
      value    = "no-cache"
      override = true
    }
  }
}

resource "aws_cloudfront_response_headers_policy" "webclient_immutable" {
  name = "meal-planner-webclient-immutable"
  custom_headers_config {
    items {
      header   = "Cache-Control"
      value    = "public, max-age=31536000, immutable"
      override = true
    }
  }
}

# Origin Access Control for S3
resource "aws_cloudfront_origin_access_control" "webclient" {
  name                              = "meal-planner-webclient-oac"
  origin_access_control_origin_type = "s3"
  signing_behavior                  = "always"
  signing_protocol                  = "sigv4"
}

# SPA deep-link routing: rewrites extensionless paths (e.g. /invite/<code>) to
# /index.html so cold-loaded client-side routes resolve. Associated only with the
# default (S3) behavior below. See spa-router.js for the full rationale.
resource "aws_cloudfront_function" "spa_router" {
  name    = "meal-planner-spa-router"
  runtime = "cloudfront-js-2.0"
  comment = "Serve index.html for extensionless SPA routes"
  publish = true
  code    = file("${path.module}/spa-router.js")
}
