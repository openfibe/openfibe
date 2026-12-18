# OpenFibe multi-agent skill

Use OpenFibe's `explore` tool for read-only project research. It runs local search agents and returns their findings. This skill covers OpenFibe search only.

- Give `explore` one to three independent tasks. Each needs a short `title` and a self-contained `prompt` with the question, relevant context and expected evidence. Agents cannot see the conversation.
- Ask for file paths, symbols and supporting lines. Review the answers together and read exact source where needed before editing.
- Keep edits and decisions with the orchestrator. Respect the current mode and user restrictions. If a search fails or leaves a gap, investigate the missing evidence with permitted tools.
