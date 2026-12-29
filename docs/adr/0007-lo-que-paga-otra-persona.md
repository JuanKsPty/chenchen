# ADR 0007 — Lo que paga otra persona se ve en Gastos y no resta de lo libre

- **Estado:** aceptada
- **Fecha:** 2026-12-29
- **Corrige:** ADR 0005, que contaba esas compras en «Llevas»

## Contexto

Una tarjeta que la persona usa y otra paga (ADR 0002) existe para saber cuánto gasta en
ella. El ADR 0005 la contó en el plan como cualquier otra, para que «Llevas» y Gastos
cuadraran sin explicar nada.

Pero esa plata no sale de la persona. Restarla de lo libre hacía que un mes con sitio de
sobra apareciera «por encima de lo libre», con avisos y sin nada que mostrar por día.

## Decisión

**Gastos dice cuánto se gastó. El plan dice cuánto le queda a la persona.** Una compra en
una tarjeta que paga otra persona entra en lo primero y no en lo segundo.

- **En Gastos no cambia nada:** cuenta en el total, en su categoría y en el flujo del mes.
  El total dice además cuánto salió de su bolsillo y cuánto pagó otra persona.
- **En el plan va aparte** (`paid_by_other`): no suma en «Llevas», en los topes, en las
  quincenas, en lo que no tiene categoría ni en los avisos. Tampoco se reconoce sola como
  un pago fijo o una compra planeada, ni entra en las sugerencias.
- **Lo que la persona dijo va primero.** Si vinculó a mano una de esas compras con un ítem,
  lo sigue pagando, y cuenta ahí y no aparte.
- **La cuenta sigue cerrando,** con un balde más: «Llevas» + lo asignado + lo que paga otra
  persona = el total de Gastos.
- **Claude y la otra app reciben la separación:** `get_month_plan`, `spending_by_category`,
  `cash_flow` y el resumen del ADR 0006 (`days[].paid_by_other`). Ahí `spend` sigue siendo
  todo el gasto, para no cambiarle el significado a quien ya lo lee.
- **`list_pending_purchases` las lista aparte,** porque sus estados nunca llegan: no están
  esperando nada.

## Consecuencias

- **Los meses pasados también cambian.** Nada de esto se guarda: el plan se calcula al
  leerlo, así que un mes que decía «por encima de lo libre» por esa tarjeta deja de decirlo.
- Un tope cuenta solo la plata de la persona. Para ver una categoría entera está Gastos.
- Si algún día esa tarjeta la paga la persona, hay que agregarla como propia, con sus
  estados.
