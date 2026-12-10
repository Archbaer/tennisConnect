BEGIN;

CREATE TABLE locations (
    user_id uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    home_lat double precision NOT NULL,
    home_lon double precision NOT NULL,
    home_area_label text NOT NULL CHECK (char_length(home_area_label) BETWEEN 1 AND 80),
    travel_lat double precision,
    travel_lon double precision,
    travel_area_label text CHECK (travel_area_label IS NULL OR char_length(travel_area_label) BETWEEN 1 AND 80),
    travel_expires_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (
        (travel_lat IS NULL AND travel_lon IS NULL AND travel_area_label IS NULL AND travel_expires_at IS NULL)
        OR (travel_lat IS NOT NULL AND travel_lon IS NOT NULL AND travel_area_label IS NOT NULL AND travel_expires_at IS NOT NULL)
    )
);

CREATE INDEX locations_home_latlon_idx ON locations (home_lat, home_lon);
CREATE INDEX locations_travel_latlon_idx ON locations (travel_lat, travel_lon);

COMMIT;
