import * as React from "react"
import { cn } from "cn"

/** Chrome 123+, Safari 26.2+ and Firefox 152+ size the box to the text in CSS; older WebKit (macOS desktop app, WebKitGTK) does not. */
const fieldSizing = typeof CSS !== "undefined" && CSS.supports("field-sizing", "content")

/**
 * A text box that grows with its text, from `min-h` up to `max-h` (by default 40% of the window or about 12 lines),
 * then scrolls inside; it shrinks again when text goes. `autoGrow={false}` keeps a fixed height (full-size editors).
 */
function Textarea({ className, autoGrow = true, ref, ...props }: React.ComponentProps<"textarea"> & { autoGrow?: boolean }) {
  const field = React.useRef<HTMLTextAreaElement>(null)

  // the fallback: the height the text needs (min-h and max-h still clamp it), after each change of text or width
  React.useLayoutEffect(() => {
    const element = field.current
    if (!autoGrow || fieldSizing || !element) return
    const fit = () => {
      element.style.height = "auto"
      element.style.height = `${element.scrollHeight + element.offsetHeight - element.clientHeight}px`
    }
    fit()
    let width = element.clientWidth
    const resize = new ResizeObserver(() => {
      if (element.clientWidth === width) return
      width = element.clientWidth
      fit()
    })
    resize.observe(element)
    element.addEventListener("input", fit)
    return () => {
      resize.disconnect()
      element.removeEventListener("input", fit)
    }
  }, [autoGrow, props.value])

  return (
    <textarea
      ref={(element) => {
        field.current = element
        if (typeof ref === "function") ref(element)
        else if (ref) ref.current = element
      }}
      data-slot="textarea"
      className={cn(
        "flex min-h-16 w-full rounded-lg border border-input bg-transparent px-2.5 py-2 text-base text-foreground transition-colors outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:bg-input/50 disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-3 aria-invalid:ring-destructive/20 md:text-sm dark:bg-input/30 dark:disabled:bg-input/80 dark:aria-invalid:border-destructive/50 dark:aria-invalid:ring-destructive/40",
        autoGrow && "field-sizing-content max-h-[min(40dvh,16rem)]",
        className
      )}
      {...props}
    />
  )
}

export { Textarea }
