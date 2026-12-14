-- Keep edited, attached or explicitly shared sources from older installations.
DELETE FROM sensor_sources s
WHERE slug IN ('bedroom-temp','bedroom-humidity','bedroom-light','bedroom-scale')
  AND room = 'My Bedroom' AND created_at = updated_at
  AND linked_module IS NULL AND linked_location_id IS NULL AND visibility = 'admin_only'
  AND NOT EXISTS (SELECT FROM sensor_source_users WHERE source_id = s.id)
  AND (slug,label,kind,adapter,config,unit,decimals,enabled,sort_order,stale_after_sec) IN (
    ('bedroom-temp','Temperature','temperature','pimix_state','{"field":"dht11.temp_c","metric":"sensor_temp_c"}'::jsonb,'°C',1,true,10,60),
    ('bedroom-humidity','Humidity','humidity','pimix_state','{"field":"dht11.humidity_pct","metric":"sensor_humidity_pct"}'::jsonb,'%',1,true,20,60),
    ('bedroom-light','Light','light','pimix_state','{"field":"ldr.analog","metric":"sensor_analog"}'::jsonb,'ADC',0,true,30,60),
    ('bedroom-scale','Scale','weight','pimix_metric','{"metric":"sensor_weight_kg"}'::jsonb,'kg',2,false,40,60)
  );

CREATE TABLE user_groups (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL UNIQUE CHECK (char_length(name) BETWEEN 1 AND 64),
  description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 200),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE user_group_members (
  group_id uuid REFERENCES user_groups(id) ON DELETE CASCADE,
  user_id uuid REFERENCES users(id) ON DELETE CASCADE,
  PRIMARY KEY (group_id,user_id)
);
CREATE INDEX memberships_by_user ON user_group_members(user_id);
CREATE TABLE group_app_permissions (
  group_id uuid REFERENCES user_groups(id) ON DELETE CASCADE,
  app_key text NOT NULL CHECK (app_key IN ('botany','inventory','chores','cassetto','vitals')),
  allowed boolean NOT NULL,
  PRIMARY KEY (group_id,app_key)
);
CREATE TABLE sensor_source_groups (
  source_id uuid REFERENCES sensor_sources(id) ON DELETE CASCADE,
  group_id uuid REFERENCES user_groups(id) ON DELETE CASCADE,
  PRIMARY KEY (source_id,group_id)
);
ALTER TABLE sensor_sources DROP CONSTRAINT sensor_sources_linked_module_check,
  ADD CHECK (linked_module IS NULL OR linked_module IN ('botany','inventory'));
ALTER TABLE portal_network_policy ADD unknown_guest_apps text[] NOT NULL DEFAULT '{}';
UPDATE portal_network_policy SET family_lan_default_apps=array_remove(family_lan_default_apps,'sensors'),
  new_member_default_apps=array_remove(new_member_default_apps,'sensors');
DELETE FROM user_app_permissions WHERE app_key='sensors';
CREATE OR REPLACE FUNCTION assign_member_apps() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO user_app_permissions(user_id,app_key,allowed)
    SELECT NEW.id,k,true FROM portal_network_policy CROSS JOIN unnest(new_member_default_apps) k
    ON CONFLICT DO NOTHING;
  RETURN NEW;
END $$;
ALTER TABLE user_app_permissions DROP CONSTRAINT user_app_permissions_app_key_check,
  ADD CHECK (app_key IN ('botany','inventory','chores','cassetto','vitals'));
