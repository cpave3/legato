-- LEG-839: pages indexed before links were have no knowledge_links rows.
-- Forgetting every page's change key makes the next scan see each page as
-- changed (an empty key differs from every real one) and index it again,
-- links and all, quietly. Needs knowledge_pages (20261205T125047_knowledge).
UPDATE knowledge_pages SET change_key = '';
