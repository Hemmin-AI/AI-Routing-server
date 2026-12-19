-- Grant the session-based model playground permission to the default 'user' group.

UPDATE policy_groups
SET permissions = permissions || '["self.playground"]'::jsonb
WHERE slug = 'user'
  AND is_system = true
  AND NOT (permissions @> '["self.playground"]'::jsonb);
