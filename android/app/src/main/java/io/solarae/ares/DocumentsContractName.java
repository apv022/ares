package io.solarae.ares;

import android.net.Uri;
import android.provider.DocumentsContract;

/** A readable name for a picked folder ("Sol" or "Sol/Music"), from its tree document ID. */
final class DocumentsContractName {
    private DocumentsContractName() {}

    static String of(Uri tree) {
        String id = DocumentsContract.getTreeDocumentId(tree);
        int colon = id.lastIndexOf(':');
        String path = colon >= 0 ? id.substring(colon + 1) : id;
        String authority = tree.getAuthority() == null ? "" : tree.getAuthority();
        String where = authority.startsWith("app.sol") ? "Sol" : authority.contains("externalstorage") ? "Phone storage" : "Folder";
        return path.isEmpty() ? where : where + " · " + path;
    }
}
