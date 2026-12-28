import { CircleAlertIcon } from 'lucide-react'
import { useEffect, useRef } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Spinner } from '@/components/ui/spinner'
import { useReturnFocus } from '@/lib/focus'
import { focusWhenReady } from './focus'
import { problemMessage } from './problem'

/**
 * What a confirmation's request calls once it went through: it closes the
 * confirmation and, once that is gone, puts focus on `target`.
 */
export type ConfirmDone = (target: () => HTMLElement | null | undefined) => void

/**
 * <ConfirmDialog open onOpenChange title description action pending failure onConfirm />
 *
 * Confirming a change to a key (an account's shortcut's, or the one another app reads
 * the summary with), as RemovePinDialog confirms removing the PIN: the
 * inverse button beside "Cancelar", the request's failure above them, with focus
 * back on that button. On success the button that opened it is gone (the view
 * changed underneath), so focus goes where the request says, after the confirmation
 * has left the page; cancelled, it goes back to that button.
 *
 * While the request runs there is no way out: "Cancelar" is disabled, "Cerrar" is
 * not shown, and Escape or a tap outside does nothing. Its answer, the key or the
 * failure, then always lands here, where the person is looking.
 */
export function ConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  action,
  pending,
  failure,
  onConfirm,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: string
  description: string
  action: string
  pending: boolean
  failure: unknown
  onConfirm: (done: ConfirmDone) => void
}) {
  const returnFocus = useReturnFocus()
  const confirmRef = useRef<HTMLButtonElement>(null)
  // Where focus goes once the confirmation has left the page.
  const focusAfter = useRef<(() => HTMLElement | null | undefined) | null>(null)

  // The button was disabled while the request ran; a failure brings it back.
  useEffect(() => {
    if (failure != null) focusWhenReady(() => confirmRef.current)
  }, [failure])

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && pending) return
        onOpenChange(next)
      }}
    >
      <DialogContent
        className="sm:max-w-104"
        showCloseButton={!pending}
        onOpenAutoFocus={() => {
          focusAfter.current = null
          returnFocus.onOpenAutoFocus()
        }}
        onCloseAutoFocus={(event) => {
          const target = focusAfter.current
          focusAfter.current = null
          if (!target) return returnFocus.onCloseAutoFocus(event)
          event.preventDefault()
          focusWhenReady(target)
        }}
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>

        {failure != null && (
          <Alert variant="attention">
            <CircleAlertIcon aria-hidden="true" />
            <AlertDescription className="text-foreground">
              {problemMessage(failure)}
            </AlertDescription>
          </Alert>
        )}

        <DialogFooter>
          <Button
            type="button"
            variant="secondary"
            onClick={() => onOpenChange(false)}
            disabled={pending}
          >
            Cancelar
          </Button>
          <Button
            ref={confirmRef}
            type="button"
            variant="destructive"
            disabled={pending}
            onClick={() =>
              onConfirm((target) => {
                focusAfter.current = target
                onOpenChange(false)
              })
            }
          >
            {pending && <Spinner />}
            {action}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
