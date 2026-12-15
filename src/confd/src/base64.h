/* SPDX-License-Identifier: BSD-3-Clause */

#ifndef BASE64_H_
#define BASE64_H_

#include <stdlib.h>

unsigned char *base64_encode(const unsigned char *src, size_t len, size_t *out_len);
unsigned char *base64_decode(const unsigned char *src, size_t len, size_t *out_len);

/* libyang rejects the line feeds base64_encode() wraps with */
static inline void strip_lf(unsigned char *str)
{
	unsigned char *src = str, *dst = str;

	while (*src) {
		if (*src != '\n')
			*dst++ = *src;
		src++;
	}

	*dst = 0;
}

#endif /* BASE64_H_ */
