## MODIFIED Requirements

### Requirement: AI-generated cover image
The system SHALL optionally generate and attach a cover image by reusing the cover generation service, storing the result through the running `image_upload` capability plugin (public CDN URL) when available and falling back to the article's `pics/` directory otherwise, generating the image in the background and reporting progress over the realtime channel, and SHALL fall back to synchronous generation when the realtime channel is unavailable.

#### Scenario: Cover generated and attached via image plugin
- **WHEN** `OPENROUTER_API_KEY` is configured, `generate_cover` is enabled, and an `image_upload` capability plugin is running
- **THEN** a cover image is generated and uploaded through the plugin
- **AND** no file is written under the article's `pics/` directory
- **AND** the returned public URL is referenced via both the `cover` and `image` frontmatter fields.

#### Scenario: Cover generated and attached locally when no plugin is available
- **WHEN** `OPENROUTER_API_KEY` is configured, `generate_cover` is enabled, and no `image_upload` capability plugin is running or the plugin upload fails
- **THEN** a cover image is generated, saved into the article's `pics/` directory, and referenced via both the `cover` and `image` frontmatter fields.

#### Scenario: Cover disabled by flag is skipped
- **WHEN** the client sends `generate_cover=false`
- **THEN** no cover is generated and no `cover` field is written.

#### Scenario: Cover generation failure does not block import
- **WHEN** cover generation fails or times out
- **THEN** the article is still created (without a cover) and a warning is returned.

#### Scenario: Progress reported via Socket.IO
- **WHEN** cover generation runs in the background
- **THEN** the system emits Socket.IO progress/completion events keyed to the import so the client can show status.
