# Migration lint policy for every service (make migrate-lint).
# A change that can fail on existing data, lose data, or break running code fails CI.
lint {
  data_depend {
    error = true
  }
  destructive {
    error = true
  }
  incompatible {
    error = true
  }
}
