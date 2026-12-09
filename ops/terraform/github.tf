removed {
  from = github_actions_secret.hostinger_api_token

  lifecycle {
    destroy = false
  }
}

removed {
  from = github_actions_secret.aws_role_arn

  lifecycle {
    destroy = false
  }
}
