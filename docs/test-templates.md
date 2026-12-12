# Reusable test templates

Open **Template Library** to browse the eight platform templates or your private templates. Platform defaults cover REST API load, login, product search, checkout, payment, stress, smoke, and endurance profiles. The values are suggestions; the server's platform limits shown during configuration preview remain the enforced ceilings. Built-ins contain no target URL or real credentials.

Choose **Use template** to copy its safe defaults into Test Configuration. Enter the target URL and any credentials for your own authorized test environment, then preview and run. The copied data is independent of the template and goes through the existing server-side validation, SSRF protection, secret encryption, job queue, and worker.

To create a private template, save a test configuration first, then choose **Save as Template** from that configuration's saved row, or choose a source configuration in Template Library. Give the template a name, description, and category. PerTaaS deliberately drops the target URL, authentication, arbitrary headers, and request body from user templates to avoid retaining credentials or payload secrets; standard `Accept` and `Content-Type` headers and non-secret load settings may be retained. Re-enter target-specific values when using it.

Private template operations are owner-scoped. Updates increment the template version. Deleting or changing a template affects future uses only; test jobs retain immutable configuration snapshots and existing results are not changed.

API endpoints (all require a bearer token):

- `GET /api/templates?category=API&type=built_in|custom`
- `GET /api/templates/{id}`
- `POST /api/templates` with `{ "name", "description", "category", "test_config_id" }`
- `PUT /api/templates/{id}` with the same fields
- `DELETE /api/templates/{id}`
- `POST /api/templates/{id}/use` returns safe configuration defaults for the existing test form.

Read operations require `tests:read`; create, update, delete and use require `tests:run`. Migration 12 creates the template table and seeds the platform library. No template stores encrypted or plaintext credentials.
