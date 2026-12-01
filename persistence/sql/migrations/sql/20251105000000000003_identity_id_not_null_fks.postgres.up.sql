-- Retry NULL-tenant rows skipped by the earlier, already-checkpointed backfill.
UPDATE identity_credential_identifiers AS ici
SET identity_id = ic.identity_id
FROM identity_credentials AS ic
JOIN identities AS i ON i.id = ic.identity_id
WHERE ici.identity_credential_id = ic.id
  AND ici.identity_id IS NULL
  AND ici.nid IS NULL
  AND ic.nid IS NULL
  AND i.nid IS NULL;

ALTER TABLE identity_credential_identifiers
    ALTER identity_id SET NOT NULL,
    ADD CONSTRAINT "identity_credential_identifiers_identities_id_fk" FOREIGN KEY (identity_id) REFERENCES identities (id) ON UPDATE RESTRICT ON DELETE CASCADE;


ALTER TABLE session_devices
    ALTER identity_id SET NOT NULL,
    ADD CONSTRAINT "session_devices_identities_id_fk" FOREIGN KEY (identity_id) REFERENCES identities (id) ON UPDATE RESTRICT ON DELETE CASCADE;
