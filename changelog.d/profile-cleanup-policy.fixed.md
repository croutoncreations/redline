- Creating or updating an execution profile now refuses a misspelled `cleanup_policy` (such as
  `on-success`). It used to be saved, and every run of the profile then ended with a failed
  finalize step and left its workspace behind.
