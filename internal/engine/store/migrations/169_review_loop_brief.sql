-- Review brief 2/3: whether a review loop writes a review brief once it
-- approves, and what the brief holds back: none (it informs), ready (its
-- run waits until the operator works through it before the stack is
-- marked ready) or merge (it is shown before the merge wait).
ALTER TABLE review_loops ADD COLUMN brief INTEGER NOT NULL DEFAULT 0;
ALTER TABLE review_loops ADD COLUMN human_gate TEXT NOT NULL DEFAULT 'none';
