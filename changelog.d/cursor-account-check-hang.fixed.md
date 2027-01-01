- Cursor accounts no longer stall the scheduler when `cursor-agent status` leaves
  a background process holding its output; the account check now stops waiting
  shortly after the command exits or times out.
