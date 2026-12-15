// Copyright (c) 2025-2026 fei_cong(https://github.com/feicong/feicong-course)
#include <linux/init.h>
#include <linux/module.h>

static int __init ddk_hello_init(void) {
	return 0;
}

static void __exit ddk_hello_exit(void) {
}

module_init(ddk_hello_init);
module_exit(ddk_hello_exit);
MODULE_DESCRIPTION("Droid DDK ARM64 validation module");
MODULE_LICENSE("GPL");
