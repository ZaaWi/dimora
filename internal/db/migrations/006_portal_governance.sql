CREATE TABLE portal_network_policy (
 id integer PRIMARY KEY CHECK (id=1),
 unknown_guest_mode text NOT NULL DEFAULT 'login_only' CHECK (unknown_guest_mode IN ('login_only','deny_all')),
 family_lan_default_apps text[] NOT NULL DEFAULT '{botany,inventory,chores}',
 new_member_default_apps text[] NOT NULL DEFAULT '{botany,inventory,chores,cassetto,vitals}',
 updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO portal_network_policy(id) VALUES (1);

CREATE TABLE network_rules (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 label text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 80),
 kind text NOT NULL CHECK (kind IN ('cidr','range')),
 cidr cidr, range_start inet, range_end inet,
 tier text NOT NULL DEFAULT 'family_lan' CHECK (tier IN ('family_lan','deny')),
 enabled boolean NOT NULL DEFAULT true, priority int NOT NULL DEFAULT 100,
 notes text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
 CHECK ((kind='cidr' AND cidr IS NOT NULL AND family(cidr)=4 AND range_start IS NULL AND range_end IS NULL)
 OR (kind='range' AND cidr IS NULL AND range_start IS NOT NULL AND range_end IS NOT NULL
 AND family(range_start)=4 AND family(range_end)=4 AND masklen(range_start)=32 AND masklen(range_end)=32 AND range_start<=range_end))
);

CREATE TABLE user_app_permissions (
 user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 app_key text NOT NULL CHECK (app_key IN ('botany','inventory','chores','cassetto','vitals','sensors')),
 allowed boolean NOT NULL, updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(user_id,app_key)
);
INSERT INTO user_app_permissions(user_id,app_key,allowed)
 SELECT id,k,k<>'sensors' FROM users CROSS JOIN unnest('{botany,inventory,chores,cassetto,vitals,sensors}'::text[]) k WHERE NOT is_admin;

-- Snapshot presets for both public registration and admin-created accounts.
CREATE FUNCTION assign_member_apps() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO user_app_permissions(user_id,app_key,allowed)
 SELECT NEW.id,k,k=ANY(new_member_default_apps) FROM portal_network_policy
 CROSS JOIN unnest('{botany,inventory,chores,cassetto,vitals,sensors}'::text[]) k;
 RETURN NEW;
END $$;
CREATE TRIGGER member_apps AFTER INSERT ON users FOR EACH ROW EXECUTE FUNCTION assign_member_apps();

CREATE TABLE sensor_sources (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 slug text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9_-]{2,64}$'),
 label text NOT NULL, room text NOT NULL,
 kind text NOT NULL DEFAULT 'custom' CHECK (kind IN ('temperature','humidity','light','weight','soil_moisture','custom')),
 adapter text NOT NULL CHECK (adapter IN ('pimix_state','pimix_metric','http_json')),
 config jsonb NOT NULL DEFAULT '{}', unit text NOT NULL DEFAULT '',
 decimals smallint NOT NULL DEFAULT 1 CHECK (decimals BETWEEN 0 AND 4),
 stale_after_sec integer NOT NULL DEFAULT 60 CHECK (stale_after_sec >= 0),
 visibility text NOT NULL DEFAULT 'admin_only' CHECK (visibility IN ('admin_only','specific_users','family_lan')),
 linked_module text CHECK (linked_module IS NULL OR linked_module='botany'),
 linked_location_id uuid REFERENCES inventory_locations(id) ON DELETE SET NULL,
 sort_order integer NOT NULL DEFAULT 100, enabled boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE sensor_source_users (
 source_id uuid REFERENCES sensor_sources(id) ON DELETE CASCADE,
 user_id uuid REFERENCES users(id) ON DELETE CASCADE, PRIMARY KEY(source_id,user_id)
);
INSERT INTO sensor_sources(slug,label,room,kind,adapter,config,unit,decimals,enabled,sort_order) VALUES
 ('bedroom-temp','Temperature','My Bedroom','temperature','pimix_state','{"field":"dht11.temp_c","metric":"sensor_temp_c"}','°C',1,true,10),
 ('bedroom-humidity','Humidity','My Bedroom','humidity','pimix_state','{"field":"dht11.humidity_pct","metric":"sensor_humidity_pct"}','%',1,true,20),
 ('bedroom-light','Light','My Bedroom','light','pimix_state','{"field":"ldr.analog","metric":"sensor_analog"}','ADC',0,true,30),
 ('bedroom-scale','Scale','My Bedroom','weight','pimix_metric','{"metric":"sensor_weight_kg"}','kg',2,false,40);

CREATE TABLE admin_audit_log (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 actor_user_id uuid REFERENCES users(id) ON DELETE SET NULL,
 actor_username text NOT NULL, action text NOT NULL, target text NOT NULL,
 detail text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_recent ON admin_audit_log(created_at DESC);
