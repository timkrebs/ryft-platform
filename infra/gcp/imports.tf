# The owner creates the container and adds version 1 before the meal-photo deploy (D384).
import {
  to = google_secret_manager_secret.this["anthropic-api-key"]
  id = "projects/${var.project_id}/secrets/anthropic-api-key"
}
