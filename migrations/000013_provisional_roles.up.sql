ALTER TABLE role_families ADD COLUMN provisional boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX role_families_provisional_title_key
    ON role_families (lower(regexp_replace(btrim(name), '[[:space:]]+', ' ', 'g')))
    WHERE provisional;
