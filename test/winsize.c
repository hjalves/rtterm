/* Prints the terminal size as "rows cols", for devices without stty. */
#include <stdio.h>
#include <sys/ioctl.h>
int main(void) { struct winsize w; if (ioctl(0, TIOCGWINSZ, &w)) return 1; printf("%d %d\n", w.ws_row, w.ws_col); return 0; }
