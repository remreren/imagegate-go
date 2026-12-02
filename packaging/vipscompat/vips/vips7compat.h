/* Stand-in for libvips' vips7compat.h, for libvips builds without the deprecated
 * API. libvips >= 8.19 leaves it out by default (Homebrew's vips does), but imgproxy
 * still includes it and uses the VIPS_SAVEABLE_* aliases from almostdeprecated.h.
 * Used only when this directory is on the include path (the Homebrew formula adds it). */
#ifndef IMAGEGATE_VIPS7COMPAT_H
#define IMAGEGATE_VIPS7COMPAT_H

#include <vips/vips.h>

#ifndef VIPS_SAVEABLE_MONO
#define VIPS_SAVEABLE_MONO VIPS_FOREIGN_SAVEABLE_MONO
#define VIPS_SAVEABLE_RGB (VIPS_FOREIGN_SAVEABLE_MONO | VIPS_FOREIGN_SAVEABLE_RGB)
#define VIPS_SAVEABLE_RGBA \
	(VIPS_FOREIGN_SAVEABLE_MONO | VIPS_FOREIGN_SAVEABLE_RGB | VIPS_FOREIGN_SAVEABLE_ALPHA)
#endif

#endif
