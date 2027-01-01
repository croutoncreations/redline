- A Codex account using `codex_home` now waits out a rate limit before asking again or
  redeeming a banked reset. The wait was lost when the directory path had a capital letter,
  as every macOS home directory does.
