# 01: The testbed-explain task and the fifth measure

**What to build:** The `testbed-explain` eval task, the runner's grading of an explanation, and the explain measure in the report. User stories 1, 2.

**Blocked by:** none

**Status:** done

- [x] `evals/tasks/testbed-explain/task.json` starts a testbed without building it and asks the question, with a 5-minute limit.
- [x] The runner grades the answer against the libraries `automap audit` lists and the manifest's pairings, without verify or eject.
- [x] The report's measures include `explain_engine`; SPEC §8.7 and §9.5 and the eval README say so.
