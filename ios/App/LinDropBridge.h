#include <stdlib.h>

char *LinDropEnsure(const char *state, const char *receive, int testLoopback);
void LinDropDiscover(const char *id, const char *address);
char *LinDropReceived(const char *id);
void LinDropPruneStaging(void);
