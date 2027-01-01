#include "lokbridge.h"

#include <dlfcn.h>
#include <limits.h>
#include <stdbool.h>
#include <stdio.h>
#include <string.h>

// Values from LibreOfficeKitEnums.h, which cannot be included from C: it
// defines a C++-only helper (lokCallbackTypeToString) outside any __cplusplus
// guard. These values are part of the LibreOfficeKit ABI and never change.
#define LOK_BRIDGE_DOCTYPE_SPREADSHEET 1
#define LOK_BRIDGE_CALLBACK_DOCUMENT_PASSWORD 20
#define LOK_BRIDGE_FEATURE_DOCUMENT_PASSWORD (1ULL << 0)

// LibreOffice validates the certificate of a signed document with NSS, and
// asks NSS to fetch missing issuer certificates from the URL the certificate
// names. NSS sends that request, and its OCSP and CRL requests, with the HTTP
// client registered through SEC_RegisterDefaultHttpClient, or its built-in one
// when none is. The built-in client ignores LibreOffice's proxy settings and
// http_proxy, and writes the URL into the request line unchecked, so a
// document could reach any host and inject lines into the request.
//
// lok_bridge_disable_nss_http registers a client that refuses every request.
// NSS registers its built-in client only while it initializes, so lok
// initializes NSS first. LibreOffice's own NSS_InitReadWrite then returns
// early and keeps the refusing client. Without fetched issuers a signature
// shows as not validated, which changes nothing in the exported PDF.
//
// The declarations below mirror NSS's seccomon.h and ocspt.h. lok resolves NSS
// at run time and its release binaries are cross-compiled, so it does not
// build against NSS headers. NSS has kept this ABI unchanged since 3.11.
typedef enum { SECFailure = -1, SECSuccess = 0 } SECStatus;
typedef void* SEC_HTTP_SERVER_SESSION;
typedef void* SEC_HTTP_REQUEST_SESSION;
typedef struct PRPollDesc PRPollDesc;
typedef unsigned short PRUint16;
typedef unsigned int PRUint32;
typedef PRUint32 PRIntervalTime;

typedef struct {
    SECStatus (*createSessionFcn)(const char*, PRUint16,
                                  SEC_HTTP_SERVER_SESSION*);
    SECStatus (*keepAliveSessionFcn)(SEC_HTTP_SERVER_SESSION, PRPollDesc**);
    SECStatus (*freeSessionFcn)(SEC_HTTP_SERVER_SESSION);
    SECStatus (*createFcn)(SEC_HTTP_SERVER_SESSION, const char*, const char*,
                           const char*, const PRIntervalTime,
                           SEC_HTTP_REQUEST_SESSION*);
    SECStatus (*setPostDataFcn)(SEC_HTTP_REQUEST_SESSION, const char*,
                                const PRUint32, const char*);
    SECStatus (*addHeaderFcn)(SEC_HTTP_REQUEST_SESSION, const char*,
                              const char*);
    SECStatus (*trySendAndReceiveFcn)(SEC_HTTP_REQUEST_SESSION, PRPollDesc**,
                                      PRUint16*, const char**, const char**,
                                      const char**, PRUint32*);
    SECStatus (*cancelFcn)(SEC_HTTP_REQUEST_SESSION);
    SECStatus (*freeFcn)(SEC_HTTP_REQUEST_SESSION);
} SEC_HttpClientFcnV1;

typedef struct {
    PRUint16 version;
    union {
        SEC_HttpClientFcnV1 ftable1;
    } fcnTable;
} SEC_HttpClientFcn;

static SECStatus refuse_create_session(const char* host, PRUint16 port,
                                       SEC_HTTP_SERVER_SESSION* session) {
    return SECFailure;
}

static SECStatus refuse_keep_alive(SEC_HTTP_SERVER_SESSION session,
                                   PRPollDesc** pollDesc) {
    return SECFailure;
}

static SECStatus refuse_free_session(SEC_HTTP_SERVER_SESSION session) {
    return SECFailure;
}

static SECStatus refuse_create_request(SEC_HTTP_SERVER_SESSION session,
                                       const char* protocol,
                                       const char* path, const char* method,
                                       const PRIntervalTime timeout,
                                       SEC_HTTP_REQUEST_SESSION* request) {
    return SECFailure;
}

static SECStatus refuse_set_post_data(SEC_HTTP_REQUEST_SESSION request,
                                      const char* data, const PRUint32 length,
                                      const char* contentType) {
    return SECFailure;
}

static SECStatus refuse_add_header(SEC_HTTP_REQUEST_SESSION request,
                                   const char* name, const char* value) {
    return SECFailure;
}

static SECStatus refuse_try_fcn(SEC_HTTP_REQUEST_SESSION request,
                                PRPollDesc** pollDesc, PRUint16* responseCode,
                                const char** contentType,
                                const char** headers, const char** data,
                                PRUint32* length) {
    return SECFailure;
}

static SECStatus refuse_cancel(SEC_HTTP_REQUEST_SESSION request) {
    return SECFailure;
}

static SECStatus refuse_free_request(SEC_HTTP_REQUEST_SESSION request) {
    return SECFailure;
}

static const SEC_HttpClientFcn refusingHttpClient = {
    .version = 1,
    .fcnTable.ftable1 = {
        refuse_create_session, refuse_keep_alive, refuse_free_session,
        refuse_create_request, refuse_set_post_data, refuse_add_header,
        refuse_try_fcn, refuse_cancel, refuse_free_request,
    },
};

// LibreOffice builds from The Document Foundation ship their own libnss3.so
// next to the program, distribution packages use the system one. Opening the
// same file LibreOffice will load keeps a single NSS instance in the process.
static void* open_nss(const char* installPath) {
    char path[PATH_MAX];
    int n = snprintf(path, sizeof path, "%s/libnss3.so", installPath);
    if (n > 0 && (size_t)n < sizeof path) {
        void* handle = dlopen(path, RTLD_NOW | RTLD_GLOBAL);
        if (handle) return handle;
    }

    return dlopen("libnss3.so", RTLD_NOW | RTLD_GLOBAL);
}

// Returns NULL on success, or a message valid until the next call. lok calls
// it once per LibreOffice initialization, which the caller serializes.
const char* lok_bridge_disable_nss_http(const char* installPath) {
    static char message[512];

    void* nss = open_nss(installPath);
    if (!nss) {
        snprintf(message, sizeof message, "open libnss3.so: %s", dlerror());
        return message;
    }

    int (*isInitialized)(void) = dlsym(nss, "NSS_IsInitialized");
    SECStatus (*noDBInit)(const char*) = dlsym(nss, "NSS_NoDB_Init");
    SECStatus (*registerClient)(const SEC_HttpClientFcn*) =
        dlsym(nss, "SEC_RegisterDefaultHttpClient");
    const SEC_HttpClientFcn* (*registeredClient)(void) =
        dlsym(nss, "SEC_GetRegisteredHttpClient");
    if (!isInitialized || !noDBInit || !registerClient || !registeredClient) {
        snprintf(message, sizeof message, "libnss3.so lacks the HTTP client API");
        return message;
    }

    if (!isInitialized() && noDBInit(NULL) != SECSuccess) {
        snprintf(message, sizeof message, "NSS_NoDB_Init failed");
        return message;
    }

    if (registerClient(&refusingHttpClient) != SECSuccess ||
        registeredClient() != &refusingHttpClient) {
        snprintf(message, sizeof message, "SEC_RegisterDefaultHttpClient failed");
        return message;
    }

    return NULL;
}

LoKit* lok_bridge_init_2(const char* installPath,
                         const char* userProfilePath) {
    return lok_init_2(installPath, userProfilePath);
}

void lok_bridge_destroy(LoKit* pOffice) {
    if (!pOffice) return;
    pOffice->pClass->destroy(pOffice);
}

// LibreOfficeKit asks for a document password through the registered callback
// and blocks until setDocumentPassword answers. The callback runs synchronously
// on the loading thread with the SolarMutex released, so answering from inside
// it is safe. A NULL password aborts the load. Only the first request of a load
// gets the password: a wrong password makes LibreOffice ask again, and
// answering NULL then stops the loop.
//
// setDocumentPassword looks the load up by the URL it was given, and crashes on
// any other. The payload is not always that URL: the filter of .doc files sends
// the file name alone. So the answer names the URL of the load, never the
// payload.
static void lok_bridge_callback(int nType, const char* pPayload, void* pData) {
    (void)pPayload;
    PasswordState* pState = (PasswordState*)pData;
    if (!pState || !pState->pURL || nType != LOK_BRIDGE_CALLBACK_DOCUMENT_PASSWORD) return;

    const char* pPassword = NULL;
    if (pState->nRequests == 0) pPassword = pState->pPassword;
    pState->nRequests++;

    pState->pOffice->pClass->setDocumentPassword(pState->pOffice,
                                                 pState->pURL, pPassword);
}

PasswordState* lok_bridge_enable_document_password(LoKit* pOffice) {
    if (!pOffice) return NULL;

    PasswordState* pState = calloc(1, sizeof(PasswordState));
    if (!pState) return NULL;
    pState->pOffice = pOffice;

    pOffice->pClass->registerCallback(pOffice, lok_bridge_callback, pState);
    pOffice->pClass->setOptionalFeatures(pOffice,
                                         LOK_BRIDGE_FEATURE_DOCUMENT_PASSWORD);

    return pState;
}

void lok_bridge_free_password_state(PasswordState* pState) {
    free(pState);
}

char* lok_bridge_get_error(LoKit* pOffice) {
    if (!pOffice) return NULL;
    return pOffice->pClass->getError(pOffice);
}

void lok_bridge_free_error(LoKit* pOffice, char* pErr) {
    if (!pOffice || !pErr) return;
    if (LIBREOFFICEKIT_HAS(pOffice, freeError)) {
        pOffice->pClass->freeError(pErr);
    } else {
        free(pErr);
    }
}

char* lok_bridge_get_version_info(LoKit* pOffice) {
    if (!pOffice) return NULL;
    return pOffice->pClass->getVersionInfo(pOffice);
}

// LOK runMacro returns 0 on failure, unlike typical C convention.
int lok_bridge_run_macro(LoKit* pOffice, const char* pURL) {
    if (!pOffice) return 0;
    return pOffice->pClass->runMacro(pOffice, pURL);
}

// trimMemory was added in LibreOffice 7.6. Older LibreOfficeKit headers do not
// declare the struct member, so referencing it (even through LIBREOFFICEKIT_HAS,
// which uses offsetof) fails to compile. Build with -DLOK_HAS_TRIM_MEMORY (via
// CGO_CFLAGS) when compiling against LibreOffice 7.6+ headers to enable the
// feature; otherwise these functions degrade to no-ops. When the member is
// present, LIBREOFFICEKIT_HAS still guards against an older runtime.
int lok_bridge_has_trim_memory(LoKit* pOffice) {
#ifdef LOK_HAS_TRIM_MEMORY
    if (!pOffice) return 0;
    return LIBREOFFICEKIT_HAS(pOffice, trimMemory);
#else
    (void)pOffice;
    return 0;
#endif
}

void lok_bridge_trim_memory(LoKit* pOffice, int nTarget) {
#ifdef LOK_HAS_TRIM_MEMORY
    if (pOffice && LIBREOFFICEKIT_HAS(pOffice, trimMemory)) {
        pOffice->pClass->trimMemory(pOffice, nTarget);
    }
#else
    (void)pOffice;
    (void)nTarget;
#endif
}

// Without a password, a password request is answered with NULL and the load
// fails instead of blocking.
LoKitDocument* lok_bridge_document_load_with_password(LoKit* pOffice,
                                                      PasswordState* pState,
                                                      const char* pURL,
                                                      const char* pOptions,
                                                      const char* pPassword) {
    if (!pOffice || !pState) return NULL;

    pState->pURL = pURL;
    pState->pPassword = (char*)pPassword;
    pState->nRequests = 0;

    LoKitDocument* pDoc =
        pOffice->pClass->documentLoadWithOptions(pOffice, pURL, pOptions);

    // nRequests stays readable after the call, so the caller can tell a
    // password rejection from any other load failure.
    pState->pURL = NULL;
    pState->pPassword = NULL;

    return pDoc;
}

void lok_bridge_document_destroy(LoKitDocument* pDoc) {
    if (!pDoc) return;
    pDoc->pClass->destroy(pDoc);
}

// Under LibreOfficeKit, Calc computes the height of a conditional format's icon
// in pixels, times the DPI scale of the tile it paints. A PDF export draws in
// 1/100 mm and takes that height as it is, so the icons come out 3.5 times too
// small (drawIconSets in sc/source/ui/view/output.cxx). A DPI scale of one
// pixel in 1/100 mm, at the 720 dpi of the device LibreOffice lays a PDF out
// on, gives the icons their size. Nothing else reads the scale in an export.
#define LOK_BRIDGE_PDF_DPI_SCALE (2540.0 / 720.0)

// find_set_dpi_scale returns comphelper::LibreOfficeKit::setDPIScale(double),
// or NULL in a LibreOffice that does not export it. LibreOfficeKit has no call
// for it, so it goes by its C++ symbol, the same in every Linux build. Debian
// merges comphelper into libmergedlo.so, other builds keep it apart.
static void (*find_set_dpi_scale(void))(double) {
    static const char* const libraries[] = {"libmergedlo.so",
                                            "libcomphelper.so"};

    for (size_t i = 0; i < sizeof(libraries) / sizeof(libraries[0]); i++) {
        // RTLD_NOLOAD: the library is LibreOffice's own copy, already loaded.
        void* handle = dlopen(libraries[i], RTLD_LAZY | RTLD_NOLOAD);
        if (!handle) continue;

        void (*setDPIScale)(double) = (void (*)(double))dlsym(
            handle, "_ZN10comphelper14LibreOfficeKit11setDPIScaleEd");
        dlclose(handle);
        if (setDPIScale) return setDPIScale;
    }

    return NULL;
}

// LOK saveAs returns 0 on failure, unlike typical C convention.
int lok_bridge_document_save_as(LoKitDocument* pDoc, const char* pURL,
                                const char* pFormat,
                                const char* pFilterOptions) {
    if (!pDoc) return 0;

    void (*setDPIScale)(double) = NULL;
    if (pFormat && strcmp(pFormat, "pdf") == 0 &&
        lok_bridge_document_get_type(pDoc) == LOK_BRIDGE_DOCTYPE_SPREADSHEET) {
        setDPIScale = find_set_dpi_scale();
    }

    if (setDPIScale) setDPIScale(LOK_BRIDGE_PDF_DPI_SCALE);
    int result = pDoc->pClass->saveAs(pDoc, pURL, pFormat, pFilterOptions);
    // LibreOffice's own default, which it restores after each tile.
    if (setDPIScale) setDPIScale(1.0);

    return result;
}

int lok_bridge_document_get_type(LoKitDocument* pDoc) {
    if (!pDoc) return -1;
    return pDoc->pClass->getDocumentType(pDoc);
}

int lok_bridge_document_get_parts(LoKitDocument* pDoc) {
    if (!pDoc) return -1;
    return pDoc->pClass->getParts(pDoc);
}

char* lok_bridge_document_get_part_info(LoKitDocument* pDoc, int nPart) {
    if (!pDoc || !LIBREOFFICEKIT_DOCUMENT_HAS(pDoc, getPartInfo)) return NULL;
    return pDoc->pClass->getPartInfo(pDoc, nPart);
}
