import type { KeyboardEvent, ReactNode } from 'react'
import { X } from 'lucide-react'
import { AnimatePresence, motion, useReducedMotion } from 'motion/react'
import { Button } from '@/components/ui/button'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { EASE_OUT } from '@/lib/ease'
import { t } from '@/lib/t'

export type ChatPanel = 'members' | 'search' | 'tasks'

export interface SidePanelProps {
  panelKey: ChatPanel
  ariaLabel: string
  title: ReactNode
  description: string
  open: boolean
  onOpenChange: (open: boolean) => void
  wide: boolean
  sheetClassName: string
  onKeyDown?: (e: KeyboardEvent<HTMLElement>) => void
  children: ReactNode
}

/** Shared responsive chat side-panel shell: sliding aside on desktop, right Sheet drawer on mobile. */
export function SidePanel({
  panelKey,
  ariaLabel,
  title,
  description,
  open,
  onOpenChange,
  wide,
  sheetClassName,
  onKeyDown,
  children,
}: SidePanelProps) {
  const reduce = useReducedMotion()
  if (wide)
    return (
      <AnimatePresence>
        {open && (
          <motion.aside
            key={panelKey}
            aria-label={ariaLabel}
            initial={reduce ? { opacity: 0 } : { opacity: 0, x: 24, filter: 'blur(4px)' }}
            animate={{ opacity: 1, x: 0, filter: 'blur(0px)' }}
            exit={reduce ? { opacity: 0 } : { opacity: 0, x: 16, filter: 'blur(2px)', transition: { duration: 0.15, ease: EASE_OUT } }}
            transition={{ duration: 0.4, ease: EASE_OUT }}
            data-panel={panelKey}
            className="w-[var(--panel)] shrink-0 border-l border-border"
            onKeyDown={onKeyDown}
          >
            <div className="flex h-full w-full flex-col">
              <div className="flex h-12 shrink-0 items-center gap-2 border-b border-border pr-2 pl-4">
                <h2 className="flex-1 text-[14px] font-medium text-foreground">{title}</h2>
                <Button variant="ghost" size="icon-sm" className="text-muted-foreground" aria-label={t('关闭')} onClick={() => onOpenChange(false)}>
                  <X />
                </Button>
              </div>
              {children}
            </div>
          </motion.aside>
        )}
      </AnimatePresence>
    )
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" className={sheetClassName}>
        <SheetHeader className="border-b border-border px-4 py-3">
          <SheetTitle className="text-[14px]">{title}</SheetTitle>
          <SheetDescription className="sr-only">{description}</SheetDescription>
        </SheetHeader>
        {children}
      </SheetContent>
    </Sheet>
  )
}
