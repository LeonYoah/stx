# Start Session

Initialize the Trellis-aware working session without starting implementation.

1. Read `.trellis/workflow.md`; it is the workflow source of truth.
2. Run `python3 ./.trellis/scripts/get_context.py` and inspect the reported git/task state.
3. Read the relevant `.trellis/spec/*/index.md` only for the layer you expect to touch.
4. Report the current state and ask what the user wants to work on.

Do not create a Trellis task, mark a task active, or start implementation without the user's explicit authorization for that step. Use `/trellis:continue` for an existing active task and `/trellis:finish-work` when implementation is complete.
