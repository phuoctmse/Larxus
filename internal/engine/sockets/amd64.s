.intel_syntax noprefix
.set base, 0x400000
.set buffer, 4096

header:
	.byte 0x7f
	.ascii "ELF"
	.byte 2, 1, 1, 0
	.quad 0
	.short 2, 62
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
	sub rsp, buffer
	mov rbp, rsp
	lea rsi, [rip + tcp]
	call copy
	test eax, eax
	js fail
	lea rsi, [rip + tcp6]
	call copy
	lea rsi, [rip + mark]
	mov edx, offset end - mark
	call print
	lea rsi, [rip + udp]
	call copy
	test eax, eax
	js fail
	lea rsi, [rip + udp6]
	call copy
	xor edi, edi
	jmp quit
fail:
	mov edi, 1
quit:
	mov eax, 60
	syscall

copy:
	mov edi, -100
	xor edx, edx
	mov eax, 257
	syscall
	test eax, eax
	js return
	mov ebx, eax
next:
	mov edi, ebx
	mov rsi, rbp
	mov edx, buffer
	xor eax, eax
	syscall
	test eax, eax
	jle return
	mov edx, eax
	mov rsi, rbp
	call print
	jmp next
print:
	mov edi, 1
	mov eax, 1
	syscall
return:
	ret

tcp:
	.asciz "/proc/net/tcp"
tcp6:
	.asciz "/proc/net/tcp6"
udp:
	.asciz "/proc/net/udp"
udp6:
	.asciz "/proc/net/udp6"
mark:
	.ascii "udp\n"
end:
