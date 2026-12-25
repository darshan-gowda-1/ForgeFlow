# VestiAI adapter

The adapter schedules a request to a running [VestiAI API](https://github.com/darshan-gowda-1/VestiAI) on a dedicated Python worker. VestiAI remains responsible for its own GPU connection and Leffa execution. A ForgeFlow worker slot limits concurrent requests. ForgeFlow does not install model weights, attach a GPU or create user images.

1. Start ForgeFlow and your VestiAI backend. Verify the GPU provider in VestiAI.
2. Create separate ForgeFlow worker and operator keys in a private workspace. Install the SDK using `python -m pip install ./sdk`.
3. In the worker terminal set FORGE_URL, FORGE_KEY (worker key), VESTIAI_URL (default http://127.0.0.1:8000/api/v1) and VESTIAI_TOKEN (a VestiAI user bearer token without the Bearer prefix). Run `python examples/vestiai.py`.
4. In a second terminal set FORGE_URL and FORGE_KEY (operator key). Copy examples/vestiai.json and replace both sample IDs with a person image and a product belonging or accessible to the VestiAI user. You can supply garment_image_id instead of product_id. Run `python examples/vestiai.py examples/vestiai.json` if you updated that file. Do not put tokens or signed URLs in a workflow.
5. The worker sends POST /api/v1/tryons, checkpoints the remote job ID and polls GET /api/v1/tryons/{id}. The result contains only status, job ID, result ID and generation time. Open VestiAI to view the output.

**Failure boundary.** A crash after remote creation and before checkpoint commit can duplicate the remote request. The adapter resumes from the saved ID when available. ForgeFlow cancellation stops local polling. To cancel an already-created remote job use the VestiAI cancellation action. This adapter uses one VestiAI identity per worker. Keep the workspace restricted to users trusted with that identity.

**Test scope.** tests/integration.py serves the expected HTTP contract on localhost and checks the authorization header, required inputs, asynchronous status transition and result. The real API, model and image quality require separate validation with your credentials and approved images.
