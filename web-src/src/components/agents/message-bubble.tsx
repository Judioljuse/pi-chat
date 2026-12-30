"use client";
// beui.dev/components/agents/message-bubble

import { type ReactNode, useContext } from "react";
import { MessageSideContext } from "@/components/agents/message-context";
import { cn } from "@/lib/utils";

export type MessageBubbleVariant =
  | "solid"
  | "soft"
  | "tint"
  | "outline"
  | "ghost"
  | "danger";
export type MessageBubbleAlign = "start" | "end";

function bubbleContentClass(variant: MessageBubbleVariant) {
  return cn(
    "relative z-0 min-w-9 max-w-[82%] rounded-2xl px-3.5 py-2.5 text-sm leading-6 text-foreground",
    "[&_a]:font-medium [&_a]:underline [&_a]:underline-offset-4 [&_code]:rounded [&_code]:bg-background/60 [&_code]:px-1 [&_code]:py-0.5 [&_code]:font-mono [&_code]:text-[0.9em] [&_ol]:my-2 [&_ol]:list-decimal [&_ol]:pl-5 [&_p+p]:mt-2 [&_pre]:my-2 [&_pre]:overflow-x-auto [&_pre]:rounded-xl [&_pre]:bg-background/60 [&_pre]:p-3 [&_ul]:my-2 [&_ul]:list-disc [&_ul]:pl-5",
    variant === "solid" && "text-bubble-me-foreground",
    variant === "ghost" && "w-full max-w-none rounded-none px-0 py-0",
    variant === "danger" && "text-destructive",
  );
}

function bubbleSurfaceClass(
  variant: MessageBubbleVariant,
  align: MessageBubbleAlign,
) {
  return cn(
    "pointer-events-none absolute inset-0 -z-10 rounded-[inherit]",
    align === "end" ? "origin-bottom-right" : "origin-bottom-left",
    variant === "solid" && "bg-bubble-me",
    variant === "soft" && "bg-muted",
    variant === "tint" && "bg-muted",
    variant === "outline" && "border border-border bg-card",
    variant === "danger" && "bg-destructive/10",
  );
}

// Chat animates the entire incoming row. Its bubble doesn't need separate Motion
// observers for the wrapper, surface and text of every historical message.
export function StaticMessageBubble({
  variant,
  className,
  children,
}: {
  variant: MessageBubbleVariant;
  className?: string;
  children: ReactNode;
}) {
  const align = useContext(MessageSideContext) ?? "start";
  return (
    <div
      data-slot="message-bubble"
      data-align={align}
      data-variant={variant}
      className={cn("group/bubble flex w-full flex-col", align === "end" ? "items-end" : "items-start")}
    >
      <div data-slot="message-bubble-content" className={cn(bubbleContentClass(variant), className)}>
        {variant !== "ghost" && <span aria-hidden="true" className={bubbleSurfaceClass(variant, align)} />}
        <div className="relative">{children}</div>
      </div>
    </div>
  );
}
