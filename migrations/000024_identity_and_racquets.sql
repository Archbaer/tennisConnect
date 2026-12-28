BEGIN;

CREATE TABLE avatars (
    id text PRIMARY KEY CHECK (id ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    asset_path text NOT NULL UNIQUE CHECK (asset_path LIKE '/avatars/%.svg' AND asset_path !~ '\.\.'),
    label text NOT NULL CHECK (char_length(btrim(label)) BETWEEN 1 AND 60),
    display_order smallint NOT NULL UNIQUE CHECK (display_order > 0)
);

CREATE TABLE racquets (
    id text PRIMARY KEY CHECK (id ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    brand text NOT NULL CHECK (char_length(btrim(brand)) BETWEEN 1 AND 40),
    model text NOT NULL CHECK (char_length(btrim(model)) BETWEEN 1 AND 80),
    icon_path text NOT NULL UNIQUE CHECK (icon_path LIKE '/racquets/%.svg' AND icon_path !~ '\.\.'),
    display_order smallint NOT NULL UNIQUE CHECK (display_order > 0)
);

INSERT INTO avatars (id, asset_path, label, display_order) VALUES
    ('portrait-01', '/avatars/portrait-01.svg', 'Green court portrait', 1),
    ('portrait-02', '/avatars/portrait-02.svg', 'Blue court portrait', 2),
    ('portrait-03', '/avatars/portrait-03.svg', 'Clay court portrait', 3),
    ('portrait-04', '/avatars/portrait-04.svg', 'Grass court portrait', 4),
    ('portrait-05', '/avatars/portrait-05.svg', 'Sunset court portrait', 5),
    ('portrait-06', '/avatars/portrait-06.svg', 'Twilight court portrait', 6),
    ('portrait-07', '/avatars/portrait-07.svg', 'Gold court portrait', 7),
    ('portrait-08', '/avatars/portrait-08.svg', 'Teal court portrait', 8);

INSERT INTO racquets (id, brand, model, icon_path, display_order) VALUES
    ('wilson-blade-98', 'Wilson', 'Blade 98', '/racquets/wilson-blade-98.svg', 1),
    ('wilson-pro-staff-97', 'Wilson', 'Pro Staff 97', '/racquets/wilson-pro-staff-97.svg', 2),
    ('babolat-pure-drive', 'Babolat', 'Pure Drive', '/racquets/babolat-pure-drive.svg', 3),
    ('babolat-pure-aero', 'Babolat', 'Pure Aero', '/racquets/babolat-pure-aero.svg', 4),
    ('yonex-ezone-98', 'Yonex', 'EZONE 98', '/racquets/yonex-ezone-98.svg', 5),
    ('yonex-vcore-100', 'Yonex', 'VCORE 100', '/racquets/yonex-vcore-100.svg', 6),
    ('other', 'Other', 'Not listed', '/racquets/other.svg', 7);

CREATE TABLE profile_racquets (
    profile_id uuid NOT NULL REFERENCES profiles (user_id) ON DELETE CASCADE,
    racquet_id text NOT NULL REFERENCES racquets (id) ON DELETE RESTRICT,
    preferred boolean NOT NULL DEFAULT false,
    display_order smallint NOT NULL CHECK (display_order BETWEEN 1 AND 3),
    PRIMARY KEY (profile_id, racquet_id),
    UNIQUE (profile_id, display_order)
);

CREATE UNIQUE INDEX profile_racquets_one_preferred_idx
    ON profile_racquets (profile_id) WHERE preferred;

ALTER TABLE profiles ADD COLUMN avatar_id text;
UPDATE profiles SET avatar_id = 'portrait-01' WHERE avatar_id IS NULL;
ALTER TABLE profiles
    ALTER COLUMN avatar_id SET NOT NULL,
    ALTER COLUMN avatar_id SET DEFAULT 'portrait-01',
    ADD CONSTRAINT profiles_avatar_id_fkey FOREIGN KEY (avatar_id) REFERENCES avatars (id);

CREATE INDEX reactions_incoming_likes_idx
    ON reactions (target_id, created_at DESC, actor_id) WHERE action = 'like';

ALTER TABLE reports DROP CONSTRAINT reports_category_check;
UPDATE reports SET category = 'other' WHERE category = 'inappropriate_photos';
ALTER TABLE reports ADD CHECK (category IN (
    'fake_profile', 'harassment', 'contact_details', 'underage', 'other', 'chat_abuse'
));

ALTER TABLE users DROP CONSTRAINT users_ban_category_check;
UPDATE users SET ban_category = 'other' WHERE ban_category = 'inappropriate_photos';
ALTER TABLE users ADD CHECK (ban_category IS NULL OR ban_category IN (
    'fake_profile', 'harassment', 'contact_details', 'underage', 'other', 'chat_abuse'
));

COMMIT;
