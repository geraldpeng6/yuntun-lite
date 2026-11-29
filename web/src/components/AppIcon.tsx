import { useState } from "react";
import { clsx } from "../clsx";
import { initials } from "../text";

export function AppIcon({ icon, name, size = "md" }: { icon?: string; name: string; size?: "sm" | "md" | "lg" }) {
  const [broken, setBroken] = useState(false);
  const isImage = !!icon && (icon.startsWith("/") || icon.startsWith("http") || icon.startsWith("data:"));
  if (isImage && !broken) {
    return (
      <span className={clsx("app-icon", size, "image")}>
        <img src={icon} alt="" loading="lazy" onError={() => setBroken(true)} />
      </span>
    );
  }
  if (icon && !isImage && icon.length <= 4) {
    return (
      <span className={clsx("app-icon", size, "glyph")} aria-hidden>
        {icon}
      </span>
    );
  }
  return (
    <span className={clsx("app-icon", size, "letter")} aria-hidden>
      {initials(name)}
    </span>
  );
}
