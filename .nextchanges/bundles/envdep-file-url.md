* Pass a `name @ file://...` direct reference in environment dependencies through to the job unchanged; deploy used to rewrite it as a local path and fail with `file doesn't exist`.
