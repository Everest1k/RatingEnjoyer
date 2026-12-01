ALTER TABLE players ADD COLUMN skill_level integer CHECK (skill_level BETWEEN 1 AND 10);
