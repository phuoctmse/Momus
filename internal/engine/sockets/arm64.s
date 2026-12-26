.set base, 0x400000
.set buffer, 4096

header:
	.byte 0x7f
	.ascii "ELF"
	.byte 2, 1, 1, 0
	.quad 0
	.short 2, 183
	.long 1
	.quad base + start - header
	.quad program - header
	.quad 0
	.long 0
	.short 64, 56, 1, 0, 0, 0

program:
	.long 1, 5
	.quad 0, base, base
	.quad end - header, end - header
	.quad 0x10000

start:
	sub sp, sp, #buffer
	adr x1, tcp
	bl copy
	tbnz w0, #31, fail
	adr x1, tcp6
	bl copy
	mov x0, #0
	b quit
fail:
	mov x0, #1
quit:
	mov x8, #93
	svc #0

copy:
	mov x0, #-100
	mov x2, #0
	mov x8, #56
	svc #0
	tbnz w0, #31, return
	mov w19, w0
next:
	mov w0, w19
	mov x1, sp
	mov x2, #buffer
	mov x8, #63
	svc #0
	cmp w0, #0
	b.le return
	mov x2, x0
	mov x0, #1
	mov x1, sp
	mov x8, #64
	svc #0
	b next
return:
	ret

tcp:
	.asciz "/proc/net/tcp"
tcp6:
	.asciz "/proc/net/tcp6"
end:
