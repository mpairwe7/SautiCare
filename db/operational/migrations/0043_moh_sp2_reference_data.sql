CREATE TABLE op.dispatch_hubs (
    version    text    NOT NULL REFERENCES op.gazetteer_versions (version),
    id         text    NOT NULL CHECK (id ~ '^[a-z][a-z0-9_.-]{0,63}$' AND id NOT IN ('elsewhere', 'other')),
    list_order int     NOT NULL,
    hub_code   text    NOT NULL DEFAULT '' CHECK (hub_code = '' OR hub_code ~ '^[A-Za-z0-9_.-]{1,64}$'),
    name_en    text    NOT NULL CHECK (name_en <> ''),
    name_lg    text    NOT NULL CHECK (name_lg <> ''),
    phone      text    NOT NULL DEFAULT '' CHECK (phone = '' OR phone ~ '^\+[1-9][0-9]{7,14}$'),
    active     boolean NOT NULL DEFAULT false CHECK (NOT active OR phone <> ''),
    PRIMARY KEY (version, id),
    UNIQUE (version, list_order)
);

CREATE TRIGGER dispatch_hubs_frozen BEFORE UPDATE OR DELETE ON op.dispatch_hubs
    FOR EACH ROW EXECUTE FUNCTION op.gazetteer_frozen();
CREATE TRIGGER dispatch_hubs_frozen_truncate BEFORE TRUNCATE ON op.dispatch_hubs
    FOR EACH STATEMENT EXECUTE FUNCTION op.gazetteer_frozen();
CREATE TRIGGER dispatch_hubs_unpublished BEFORE INSERT ON op.dispatch_hubs
    FOR EACH ROW EXECUTE FUNCTION op.gazetteer_unpublished();

GRANT SELECT ON op.dispatch_hubs TO op_intake, op_ivr, op_dispatch, op_readonly;

ALTER TABLE op.wards
    ADD COLUMN dhis2_orgunit_id text NOT NULL DEFAULT ''
        CHECK (dhis2_orgunit_id = '' OR dhis2_orgunit_id ~ '^[A-Za-z0-9_.-]{1,64}$'),
    ADD COLUMN dispatch_hub_id text
        CHECK (dispatch_hub_id IS NULL OR dispatch_hub_id ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    ADD CONSTRAINT wards_dispatch_hub_fkey
        FOREIGN KEY (version, dispatch_hub_id) REFERENCES op.dispatch_hubs (version, id);

ALTER TABLE op.facilities
    ADD COLUMN mfl_code text NOT NULL DEFAULT ''
        CHECK (mfl_code = '' OR mfl_code ~ '^[A-Za-z0-9_.-]{1,64}$'),
    ADD COLUMN dhis2_orgunit_id text NOT NULL DEFAULT ''
        CHECK (dhis2_orgunit_id = '' OR dhis2_orgunit_id ~ '^[A-Za-z0-9_.-]{1,64}$'),
    ADD COLUMN facility_level text NOT NULL DEFAULT 'unknown'
        CHECK (facility_level IN ('hc2', 'hc3', 'hc4', 'community_hospital', 'gh', 'rrh', 'nrh', 'pnfp', 'pfp', 'unknown')),
    ADD COLUMN capabilities text[] NOT NULL DEFAULT '{}'
        CHECK (array_position(capabilities, NULL) IS NULL
               AND capabilities <@ ARRAY['bemonc', 'cemonc_9', 'theatre', 'blood_transfusion', 'nicu', 'newborn_level2', 'etat', 'emergency_unit', 'icu', 'oxygen', 'sickle_cell']::text[]),
    ADD COLUMN operating_hours text NOT NULL DEFAULT 'unknown'
        CHECK (operating_hours IN ('24_7', 'daytime', 'unknown'));
