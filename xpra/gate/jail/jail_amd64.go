package jail

// Not in the syscall package.
const (
	sysProcessVMReadv  = 310
	sysProcessVMWritev = 311
	sysSeccomp         = 317
	sysBPF             = 321
	sysUserfaultfd     = 323
)
