- One Grok Bot runtime connection can hold at most 15 in-flight callback reads,
  so another connection's completion callback can still be admitted.
