-- +goose Up
-- An rpm metadata file of a plain name, primary.xml.gz, changes under it. Rows cached as kept for good before that
-- was told apart are asked for again, those named by their checksum stay.
UPDATE upstream_cache
SET immutable = false
WHERE format = 'rpm'
	AND immutable
	AND path ~ '(^|/)repodata/'
	AND path !~ '(^|/)repodata/([^/]+/)*[0-9a-f]{32,128}-[^/]*$'
	AND path NOT LIKE '%.rpm';

-- +goose Down
SELECT 1;
