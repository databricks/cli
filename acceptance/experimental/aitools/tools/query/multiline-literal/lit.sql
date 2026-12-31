-- a comment outside the literal is still dropped
SELECT 'first
-- second

    third' AS v
