## Public navigation and document layout (2026-12-28)

- **PR.** #510
- **Done.** Aligned the wordmark, navigation and footer on support, legal and app fallback pages with the public site. German pages link to the German science and FAQ routes and label links to English documents. App fallbacks expose the German version. Document titles render immediately, including when motion is enabled. Published terms, privacy text, consent and app routing are unchanged.
- **Open.** Verify the two domains together after deployment, including the language switches, form destinations and guide links.
- **Deploy.** Merge after the required checks pass. The `site` job in `deploy.yml` publishes the static export and verifies hosting. No manual deployment.
