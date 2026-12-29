# ADR 0008 — Lo que prestas no es gasto, y lo que te devuelven no es ingreso

- **Estado:** aceptada
- **Fecha:** 2026-12-29

## Contexto

Plata que la persona le presta a alguien sale de su cuenta igual que una compra, y el banco
la imprime igual. chenchén solo sabía dos cosas de una salida: que es gasto o que es una
transferencia entre cuentas propias. Un préstamo no es ninguna: contaba como gasto, restaba
de lo libre del mes y, al volver, aparecía como un ingreso. Y nada decía quién debe.

## Decisión

**Un préstamo es un tipo de movimiento más, `loan`, y una persona.**

- `loan` se suma a `entry_kind`. No está en lo que cuenta como gasto ni como ingreso, así que
  Gastos, el flujo, el plan y el resumen del ADR 0006 lo dejan fuera sin tocarlos.
- **Solo lo dice la persona.** Es siempre un `user_kind`: ningún lector de estados ni ninguna
  regla lo pone.
- La tabla `loans` une la línea con el nombre. El mismo nombre con otras mayúsculas o tildes
  es la misma persona.
- **El signo dice qué es:** una salida es lo que prestó; una entrada, lo que le devolvieron.
  «Te deben» es la resta, por persona.
- **El saldo no cambia.** La plata salió de la cuenta, y eso lo dice el banco.
- Se deshace quitando el nombre, y la línea vuelve a ser lo que decían su importador y su
  categoría. Marcarla como transferencia también le quita el préstamo.
- Claude lo lee con `list_loans` y lo marca con `set_loan`. El asistente de la app solo lee.

## Límites

- Solo líneas impresas: una compra anotada sigue siendo gasto (ADR 0002).
- Una línea entera, no una parte. Una cena que pagaste por todos no se puede partir.
- Lo que te deben **no suma al patrimonio**. El patrimonio es lo que dicen los bancos.

## Consecuencias

- Marcar un préstamo de un mes pasado cambia el gasto y el plan de ese mes.
- PostgreSQL no puede quitar un valor de un enum: al revertir la migración, `loan` queda sin
  uso y sus líneas vuelven a lo que dijo el importador.
