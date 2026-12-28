# Sequential replication

After scoring the first sequential panel, Recent had the lowest average regret and used Base on 9.86% of disagreements. This led to a separate check on 2,048 new seeds starting at 43,000,000.

Keep the two fitted selectors and all original controls frozen. Add Blind10, a rule that uses Base with probability 0.10 on disagreements, independently of recent outcomes. Compare Recent with Blind10, both learned selectors and fixed policies on equally weighted mean 1,000-turn regret. Report all three rate pairs. The random rule matches the approximate overall fraction of fallbacks on the first panel. Each policy generates its own history. The number of opportunities to fall back can differ.
