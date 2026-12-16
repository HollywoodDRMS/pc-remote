// The private tunnel, written in Go (host/cmd/link).
#include <stdlib.h>
void LinkStart(char *dir, char *name);
char *LinkStatus(void);
void LinkWake(void);
void LinkSignOut(void);
int LinkDoor(char *host, int port);
