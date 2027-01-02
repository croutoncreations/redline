- A public Grok Bot callback token can hold only one in-flight body read, so replaying
  one pending token cannot fill the callback pool and block other jobs.
