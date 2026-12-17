# vars
variable "region" {
  type    = string
  default = "us-west-1"
}

variable "profile" {
  type    = string
  default = "" #TODO - change during local tf apply
}

variable "twilio_user" {
  type    = string
  default = "twilio_user"
}

variable "twilio_pass" {
  type    = string
  default = "twilio_pass"
}

variable "twilio_source" {
  type    = string
  default = "twilio_source"
}

variable "twilio_destination" {
  type    = string
  default = "twilio_destination"
}

variable "nexmo_key" {
  type    = string
  default = "/chadedwardsapi/nexmokey"
}

variable "nexmo_secret" {
  type    = string
  default = "/chadedwardsapi/nexmosecret"
}

variable "nexmo_source" {
  type    = string
  default = "/chadedwardsapi/nexmosource"
}

variable "nexmo_destination" {
  type    = string
  default = "/chadedwardsapi/nexmodestination"
}

variable "gmail_email" {
  type    = string
  default = "/chadedwardsapi/gmailemail"
}

variable "gmail_password" {
  type    = string
  default = "/chadedwardsapi/gmailpassword"
}

variable "gmail_destination" {
  type    = string
  default = "/chadedwardsapi/gmaildestination"
}

variable "jwt_key" {
  type    = string
  default = "/chadedwardsapi/jwtkey"
}

variable "positionstack_key" {
  type    = string
  default = "/chadedwardsapi/positionstack_key"
}

variable "gpt_key" {
  type    = string
  default = "/chadedwards/gpt_key"
}

variable "gemini_key" {
  type    = string
  default = "/chadedwards/gemini_key"
}

variable "api_domain_name" {
  type    = string
  default = "api.chadedwardsband.com"
}

variable "chadedwardsband_zone_id" {
  type    = string
  default = "Z07230841WGGQO6S2Y4IA"
}

# provider
terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 3.0"
    }
  }
}

provider "aws" {
  profile = var.profile
  region  = var.region
}

# Lambda
resource "aws_lambda_alias" "server_live" {
  name             = "live"
  description      = "set a live alias"
  function_name    = aws_lambda_function.server.arn
  function_version = aws_lambda_function.server.version
}

resource "aws_lambda_function" "server" {
  filename         = "../lambda.zip"
  function_name    = "chadedwardsapi"
  role             = aws_iam_role.lambda_role.arn
  handler          = "lambda-lambda"
  runtime          = "go1.x"
  source_code_hash = filebase64sha256("../lambda.zip")
  timeout          = 15
  environment {
    variables = {
      TWILIO_USER        = data.aws_ssm_parameter.twilio_user.value
      TWILIO_PASS        = data.aws_ssm_parameter.twilio_pass.value
      TWILIO_SOURCE      = data.aws_ssm_parameter.twilio_source.value
      TWILIO_DESTINATION = data.aws_ssm_parameter.twilio_destination.value
      NEXMO_KEY          = data.aws_ssm_parameter.nexmo_key.value
      NEXMO_SECRET       = data.aws_ssm_parameter.nexmo_secret.value
      NEXMO_SOURCE       = data.aws_ssm_parameter.nexmo_source.value
      NEXMO_DESTINATION  = data.aws_ssm_parameter.nexmo_destination.value
      GMAIL_EMAIL        = data.aws_ssm_parameter.gmail_email.value
      GMAIL_PASSWORD     = data.aws_ssm_parameter.gmail_password.value
      GMAIL_DESTINATION  = data.aws_ssm_parameter.gmail_destination.value
      JWT_KEY            = data.aws_ssm_parameter.jwt_key.value
      POSITIONSTACK_KEY  = data.aws_ssm_parameter.positionstack_key.value
      OPENAI_API_KEY     = data.aws_ssm_parameter.gpt_key.value
      GEMINI_API_KEY     = data.aws_ssm_parameter.gemini_key.value
    }
  }
}

data "aws_ssm_parameter" "gemini_key" {
  name            = var.gemini_key
  with_decryption = true
}

# IAM
resource "aws_iam_role" "lambda_role" {
  name               = "chadedwardsapi-lambda-role"
  assume_role_policy = <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Action": "sts:AssumeRole",
      "Principal": {
        "Service": "lambda.amazonaws.com"
      },
      "Effect": "Allow",
      "Sid": ""
    }
  ]
}
EOF
}

resource "aws_iam_role_policy_attachment" "cloudwatch-attach" {
  role       = aws_iam_role.lambda_role.name
  policy_arn = "arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"
}

resource "aws_iam_policy" "s3-policy" {
  name        = "chadedwardsapi-lambda-s3-policy"
  description = "Grants lambda access to s3"
  policy      = <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": [
        "s3:*"
      ],
      "Resource": "arn:aws:s3:::*"
    }
  ]
}
EOF
}

resource "aws_iam_role_policy_attachment" "ssm-policy-attach" {
  role       = aws_iam_role.lambda_role.name
  policy_arn = aws_iam_policy.ssm-policy.arn
}

resource "aws_iam_policy" "ssm-policy" {
  name        = "chadedwardsapi-lambda-ssm-policy"
  description = "Grants lambda access to ssm"
  policy      = <<EOF
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": [
        "ssm:GetParameter"
      ],
      "Resource": "arn:aws:ssm:::*"
    }
  ]
}
EOF
}

resource "aws_iam_role_policy_attachment" "s3-policy-attach" {
  role       = aws_iam_role.lambda_role.name
  policy_arn = aws_iam_policy.s3-policy.arn
}

# API Gateway
resource "aws_apigatewayv2_api" "server" {
  name          = "chadedwardsapi"
  protocol_type = "HTTP"
}

resource "aws_apigatewayv2_stage" "server" {
  api_id      = aws_apigatewayv2_api.server.id
  name        = "$default"
  auto_deploy = true
}

resource "aws_apigatewayv2_integration" "server" {
  api_id                 = aws_apigatewayv2_api.server.id
  integration_type       = "AWS_PROXY"
  integration_uri        = aws_lambda_alias.server_live.invoke_arn
  payload_format_version = "2.0"
}

resource "aws_apigatewayv2_route" "server_root" {
  api_id    = aws_apigatewayv2_api.server.id
  route_key = "ANY /"
  target    = "integrations/${aws_apigatewayv2_integration.server.id}"
}

resource "aws_apigatewayv2_route" "server_proxy" {
  api_id    = aws_apigatewayv2_api.server.id
  route_key = "ANY /{proxy+}"
  target    = "integrations/${aws_apigatewayv2_integration.server.id}"
}

resource "aws_lambda_permission" "server_apigw" {
  statement_id  = "AllowExecutionFromAPIGateway"
  action        = "lambda:InvokeFunction"
  function_name = aws_lambda_alias.server_live.arn
  principal     = "apigateway.amazonaws.com"
  source_arn    = "${aws_apigatewayv2_api.server.execution_arn}/*/*"
}

# custom domain
resource "aws_acm_certificate" "api" {
  domain_name       = var.api_domain_name
  validation_method = "DNS"

  lifecycle {
    create_before_destroy = true
  }
}

resource "aws_route53_record" "api_cert_validation" {
  for_each = {
    for dvo in aws_acm_certificate.api.domain_validation_options : dvo.domain_name => {
      name   = dvo.resource_record_name
      type   = dvo.resource_record_type
      record = dvo.resource_record_value
    }
  }
  zone_id         = var.chadedwardsband_zone_id
  name            = each.value.name
  type            = each.value.type
  records         = [each.value.record]
  ttl             = 60
  allow_overwrite = true
}

resource "aws_acm_certificate_validation" "api" {
  certificate_arn         = aws_acm_certificate.api.arn
  validation_record_fqdns = [for r in aws_route53_record.api_cert_validation : r.fqdn]
}

resource "aws_apigatewayv2_domain_name" "server" {
  domain_name = var.api_domain_name
  domain_name_configuration {
    certificate_arn = aws_acm_certificate_validation.api.certificate_arn
    endpoint_type   = "REGIONAL"
    security_policy = "TLS_1_2"
  }
}

resource "aws_apigatewayv2_api_mapping" "server" {
  api_id      = aws_apigatewayv2_api.server.id
  domain_name = aws_apigatewayv2_domain_name.server.id
  stage       = aws_apigatewayv2_stage.server.id
}

resource "aws_route53_record" "api" {
  zone_id = var.chadedwardsband_zone_id
  name    = var.api_domain_name
  type    = "A"

  alias {
    name                   = aws_apigatewayv2_domain_name.server.domain_name_configuration[0].target_domain_name
    zone_id                = aws_apigatewayv2_domain_name.server.domain_name_configuration[0].hosted_zone_id
    evaluate_target_health = false
  }
}

# db
resource "aws_s3_bucket" "chadedwardsapi" {
  bucket = "chadedwardsapi"
}

resource "aws_s3_bucket_policy" "chadedwardsapi_s3" {
  bucket = "chadedwardsapi"
  policy = data.aws_iam_policy_document.allow_lambda_s3.json
}

data "aws_iam_policy_document" "allow_lambda_s3" {
  statement {
    principals {
      type        = "AWS"
      identifiers = [aws_iam_role.lambda_role.arn]
    }
    actions = [
      "s3:*"
    ]
    resources = [
      "arn:aws:s3:::chadedwardsapi",
      "arn:aws:s3:::chadedwardsapi/*"
    ]
  }
}

data "aws_ssm_parameter" "twilio_user" {
  name            = var.twilio_user
  with_decryption = true
}

data "aws_ssm_parameter" "twilio_pass" {
  name            = var.twilio_pass
  with_decryption = true
}

data "aws_ssm_parameter" "twilio_source" {
  name            = var.twilio_source
  with_decryption = false
}

data "aws_ssm_parameter" "twilio_destination" {
  name            = var.twilio_destination
  with_decryption = false
}

data "aws_ssm_parameter" "nexmo_key" {
  name            = var.nexmo_key
  with_decryption = true
}

data "aws_ssm_parameter" "nexmo_secret" {
  name            = var.nexmo_secret
  with_decryption = true
}

data "aws_ssm_parameter" "nexmo_source" {
  name            = var.nexmo_source
  with_decryption = false
}

data "aws_ssm_parameter" "nexmo_destination" {
  name            = var.nexmo_destination
  with_decryption = false
}

data "aws_ssm_parameter" "gmail_email" {
  name            = var.gmail_email
  with_decryption = false
}

data "aws_ssm_parameter" "gmail_password" {
  name            = var.gmail_password
  with_decryption = true
}

data "aws_ssm_parameter" "gmail_destination" {
  name            = var.gmail_destination
  with_decryption = false
}

data "aws_ssm_parameter" "jwt_key" {
  name            = var.jwt_key
  with_decryption = true
}

data "aws_ssm_parameter" "positionstack_key" {
  name            = var.positionstack_key
  with_decryption = false
}

data "aws_ssm_parameter" "gpt_key" {
  name            = var.gpt_key
  with_decryption = true
}

# backend
terraform {
  backend "s3" {
    bucket  = "remotebackend"
    key     = "chadedwardsapi/terraform.tfstate"
    region  = "us-west-1"
    profile = ""
  }
}

data "terraform_remote_state" "chadedwardsapi" {
  backend = "s3"
  config = {
    bucket  = "remotebackend"
    key     = "chadedwardsapi/terraform.tfstate"
    region  = "us-west-1"
    profile = var.profile
  }
}
