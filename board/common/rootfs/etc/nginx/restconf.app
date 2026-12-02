# /telemetry/optics is for streaming (not used atm)
location ~ ^/(restconf|yang|.well-known)/ {
    include /etc/nginx/restconf-access.conf;
    include /etc/nginx/restconf-rate-limit.conf;

    # A little longer than the RESTCONF server waits, see /etc/default/confd
    grpc_read_timeout 130s;
    include /etc/nginx/restconf-proxy.conf;
}

# Event streams stay open, rousette sends a keep-alive every 55 s
location /streams/ {
    include /etc/nginx/restconf-access.conf;
    include /etc/nginx/restconf-rate-limit.conf;
    limit_conn restconf_streams 16;
    limit_conn_status 429;
    grpc_read_timeout 120s;
    include /etc/nginx/restconf-proxy.conf;
}

# Software bundle upload, the token is a file confd creates
location ~ "^/upload/(?<upload_token>[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12})$" {
    include /etc/nginx/restconf-access.conf;
    include /etc/nginx/restconf-rate-limit.conf;
    limit_except PUT {
        deny all;
    }
    if (!-f /var/tmp/upload/token/$upload_token) {
        return 404;
    }
    # The path is the permission, keep it out of the log.  Any error_page
    # here stops the inherited one, which logs from its own location.
    access_log off;
    error_page 599 /50x.html;

    alias /var/tmp/upload/token/$upload_token;
    dav_methods PUT;
    create_full_put_path off;
    # Same as max-bundle-download-size in the RAUC system.conf
    client_max_body_size 1g;
    client_body_temp_path /var/tmp/upload/spool;
}
