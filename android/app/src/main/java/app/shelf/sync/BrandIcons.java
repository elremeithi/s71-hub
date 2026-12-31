package app.shelf.sync;

/** Official service artwork is a separate category from theme-tinted navigation glyphs. */
final class BrandIcons {
    private BrandIcons() {}
    static int forService(String id) {
        return switch (id) {
            case "pihole", "pi-hole" -> R.drawable.brand_pihole;
            case "immich" -> R.drawable.brand_immich;
            case "vaultwarden" -> R.drawable.brand_vaultwarden;
            case "fastdav" -> R.drawable.brand_fastdav;
            case "flowchat" -> R.drawable.brand_flowchat;
            case "raidpilot" -> R.drawable.brand_raidpilot;
            case "shelf" -> R.drawable.brand_shelf;
            case "syncking" -> R.drawable.brand_syncking;
            case "dialdeck" -> R.drawable.brand_dialdeck;
            default -> 0;
        };
    }
    static boolean isLogo(int image) {
        return image == R.drawable.brand_pihole || image == R.drawable.brand_immich ||
                image == R.drawable.brand_vaultwarden || image == R.drawable.brand_fastdav ||
                image == R.drawable.brand_flowchat || image == R.drawable.brand_raidpilot ||
                image == R.drawable.brand_shelf || image == R.drawable.brand_syncking ||
                image == R.drawable.brand_dialdeck;
    }
    // SRC_ATOP with fully transparent color leaves the official artwork unchanged,
    // including recycled RemoteViews; ordinary icons keep their normal UI state tint.
    static int tint(int image, int ordinaryColor) {
        return isLogo(image) ? android.graphics.Color.TRANSPARENT : ordinaryColor;
    }
}
