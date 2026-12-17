// emutls 兼容层：部分预编译库（如 duckdb-go-bindings）使用旧版 MinGW GCC
// 的 emutls 线程局部存储模型，而新版 MSYS2 GCC 默认使用原生 TLS，
// 链接时会缺少 __emutls_get_address 与 __emutls_v.* 符号。
// 这里提供最小实现，使 Windows Lite 版可以在新版 MinGW-w64 上完成链接。
#include <windows.h>
#include <stddef.h>
#include <stdlib.h>
#include <string.h>

// 与 MinGW GCC 生成的控制块布局保持一致：依次为 size、align、object。
struct emutls_address {
  size_t size;
  size_t align;
  void *value;
};

// 当前工具链 libstdc++ 使用原生 TLS 定义的同名变量；让旧库的 emutls 访问
// 与 libstdc++ 内部的 std::call_once 共享同一份线程局部存储。
extern __thread void *native_once_call __asm__("_ZSt11__once_call");
extern __thread void *native_once_callable __asm__("_ZSt15__once_callable");

// 预编译库引用的线程局部存储控制结构。
struct emutls_address emutls_once_call __asm__("__emutls_v._ZSt11__once_call") = {sizeof(void *), sizeof(void *), NULL};
struct emutls_address emutls_once_callable __asm__("__emutls_v._ZSt15__once_callable") = {sizeof(void *), sizeof(void *), NULL};

struct emutls_entry {
  struct emutls_address *key;
  void *mem;
  struct emutls_entry *next;
};

static DWORD g_tls_index = TLS_OUT_OF_INDEXES;
static INIT_ONCE g_init_once = INIT_ONCE_STATIC_INIT;

static BOOL CALLBACK init_tls(PINIT_ONCE once, PVOID param, PVOID *ctx) {
  (void)once;
  (void)param;
  (void)ctx;
  g_tls_index = TlsAlloc();
  return g_tls_index != TLS_OUT_OF_INDEXES;
}

void *__emutls_get_address(struct emutls_address *addr) {
  if (addr == &emutls_once_call) {
    return (void *)&native_once_call;
  }
  if (addr == &emutls_once_callable) {
    return (void *)&native_once_callable;
  }
  InitOnceExecuteOnce(&g_init_once, init_tls, NULL, NULL);
  struct emutls_entry *head = (struct emutls_entry *)TlsGetValue(g_tls_index);
  for (struct emutls_entry *entry = head; entry != NULL; entry = entry->next) {
    if (entry->key == addr) {
      return entry->mem;
    }
  }
  size_t size = addr->size ? addr->size : sizeof(void *);
  size_t align = addr->align ? addr->align : sizeof(void *);
  if (align < sizeof(void *)) {
    align = sizeof(void *);
  }
  void *mem = _aligned_malloc(size, align);
  if (mem == NULL) {
    abort();
  }
  memset(mem, 0, size);
  struct emutls_entry *entry = (struct emutls_entry *)malloc(sizeof(*entry));
  if (entry == NULL) {
    abort();
  }
  entry->key = addr;
  entry->mem = mem;
  entry->next = head;
  TlsSetValue(g_tls_index, entry);
  return mem;
}
