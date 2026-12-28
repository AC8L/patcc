/*
 * A library that says, for each program it is loaded into, whether the
 * processor runs an ARMv7 instruction. check-armv6.sh has it loaded into the
 * programs that patcc starts.
 *
 * It appends one line to the file that ARMV7_PROBE names: the program's path
 * and "ARMv7 instruction runs" or "ARMv7 instruction refused".
 */
#include <fcntl.h>
#include <signal.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ucontext.h>
#include <unistd.h>

static volatile sig_atomic_t refused;

static void skip(int number, siginfo_t *info, void *context)
{
	(void)number;
	(void)info;
	refused = 1;
	((ucontext_t *)context)->uc_mcontext.arm_pc += 4;
}

__attribute__((constructor)) static void probe(void)
{
	struct sigaction ours, before;
	char line[4200];
	const char *said, *file = getenv("ARMV7_PROBE");
	ssize_t length;
	int out;

	if (file == NULL)
		return;
	memset(&ours, 0, sizeof ours);
	ours.sa_sigaction = skip;
	ours.sa_flags = SA_SIGINFO;
	sigaction(SIGILL, &ours, &before);
	/* movw r0, #0: compilers use it everywhere in code for ARMv7. */
	__asm__ volatile(".inst 0xe3000000" : : : "r0");
	sigaction(SIGILL, &before, NULL);

	length = readlink("/proc/self/exe", line, 4096);
	if (length < 0)
		length = 0;
	said = refused ? ": ARMv7 instruction refused\n" : ": ARMv7 instruction runs\n";
	memcpy(line + length, said, strlen(said));
	length += strlen(said);
	out = open(file, O_WRONLY | O_CREAT | O_APPEND, 0644);
	if (out < 0 || write(out, line, length) != length)
		_exit(99);
	close(out);
}
