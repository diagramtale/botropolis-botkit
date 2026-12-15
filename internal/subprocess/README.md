# `subprocess`

**Holds:** owning a spawned program to the end: its own process group,
SIGTERM then SIGKILL after a grace period to the whole group (`Stop`), or
SIGKILL to it at once (`Kill`), its exit
status, and the tail of its standard error quoted in its failure.
`StartWithOutputAsSet` leaves standard output and error as the caller set
them, so one file given as both stays one, and quotes nothing. Tested against
real processes in `process_test.go`.
