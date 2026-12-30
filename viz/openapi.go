package viz

// OpenAPISpec returns the OpenAPI 3.0 specification for the viz REST API
func OpenAPISpec() string {
	return `openapi: 3.0.3
info:
  title: AgentMesh Visualization API
  description: |
    REST API for the AgentMesh visualization server. Provides endpoints for:
    - Graph management and execution
    - Run monitoring and control
    - Event streaming and analytics
    - Test management
  version: 1.0.0
  contact:
    name: AgentMesh
    url: https://github.com/hupe1980/agentmesh

servers:
  - url: http://127.0.0.1:8080
    description: Local development server

tags:
  - name: graphs
    description: Graph registration and execution
  - name: runs
    description: Run monitoring and control
  - name: tests
    description: Test suite management
  - name: websocket
    description: Real-time event streaming

paths:
  /api/graphs:
    get:
      tags: [graphs]
      summary: List all registered graphs
      description: Returns a list of graph IDs that have been registered with the server
      responses:
        '200':
          description: Successful response
          content:
            application/json:
              schema:
                type: object
                properties:
                  graphs:
                    type: array
                    items:
                      type: string
                    example: ["weather-agent", "chat-agent", "workflow-1"]

  /api/graphs/{graphId}/run:
    post:
      tags: [graphs]
      summary: Execute a graph
      description: Starts execution of a registered graph with the provided input
      parameters:
        - name: graphId
          in: path
          required: true
          description: ID of the graph to execute
          schema:
            type: string
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              additionalProperties: true
              example:
                query: "What's the weather in Berlin?"
      responses:
        '200':
          description: Graph execution started
          content:
            application/json:
              schema:
                type: object
                properties:
                  run_id:
                    type: string
                    description: Unique identifier for this execution
                    example: "3f4d5e6a7b8c9d0e"
        '404':
          description: Graph not found
        '500':
          description: Execution failed

  /api/graphs/{graphId}/mermaid:
    get:
      tags: [graphs]
      summary: Get graph visualization
      description: Returns a Mermaid flowchart diagram of the graph topology
      parameters:
        - name: graphId
          in: path
          required: true
          schema:
            type: string
        - name: direction
          in: query
          required: false
          description: Flow direction (TD, LR, etc.)
          schema:
            type: string
            default: TD
      responses:
        '200':
          description: Mermaid diagram
          content:
            application/json:
              schema:
                type: object
                properties:
                  mermaid:
                    type: string
                    example: "graph TD\\n  start --> node1\\n  node1 --> end"
        '404':
          description: Graph not found

  /api/runs:
    get:
      tags: [runs]
      summary: List all runs
      description: Returns a list of all execution runs with their status
      responses:
        '200':
          description: List of runs
          content:
            application/json:
              schema:
                type: object
                properties:
                  runs:
                    type: array
                    items:
                      $ref: '#/components/schemas/RunSummary'

  /api/runs/{runId}:
    get:
      tags: [runs]
      summary: Get run details
      description: Returns detailed information about a specific run
      parameters:
        - name: runId
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: Run details
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/RunDetails'
        '404':
          description: Run not found

  /api/runs/{runId}/events:
    get:
      tags: [runs]
      summary: Get run events
      description: Returns all events for a specific run
      parameters:
        - name: runId
          in: path
          required: true
          schema:
            type: string
        - name: types
          in: query
          description: Comma-separated event types
          schema:
            type: string
        - name: nodes
          in: query
          description: Comma-separated node names
          schema:
            type: string
        - name: search
          in: query
          description: Substring of node, event type or error
          schema:
            type: string
        - name: start_time
          in: query
          description: Inclusive RFC3339 start
          schema:
            type: string
        - name: end_time
          in: query
          description: Inclusive RFC3339 end
          schema:
            type: string
        - name: limit
          in: query
          description: Maximum page size, zero for all matches
          schema:
            type: integer
        - name: offset
          in: query
          required: false
          description: Number of events to skip
          schema:
            type: integer
            default: 0
      responses:
        '200':
          description: List of events
          content:
            application/json:
              schema:
                type: object
                properties:
                  total:
                    type: integer
                    description: Matching events before pagination
                  events:
                    type: array
                    items:
                      $ref: '#/components/schemas/Event'
        '404':
          description: Run not found

  /api/runs/{runId}/state:
    get:
      tags: [runs]
      summary: Get run state
      description: Returns the current state of a run from the latest checkpoint
      parameters:
        - name: runId
          in: path
          required: true
          schema:
            type: string
        - name: superstep
          in: query
          required: false
          description: Load state from specific superstep
          schema:
            type: integer
      responses:
        '200':
          description: Run state
          content:
            application/json:
              schema:
                type: object
                additionalProperties: true
        '404':
          description: Run or checkpoint not found

  /api/runs/{runId}/analytics:
    get:
      tags: [runs]
      summary: Get run analytics
      description: Returns cost and performance analytics for a completed run
      parameters:
        - name: runId
          in: path
          required: true
          schema:
            type: string
      responses:
        '200':
          description: Analytics data
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Analytics'
        '404':
          description: Run not found or analytics not available

  /api/runs/{runId}/control:
    post:
      tags: [runs]
      summary: Control run execution
      description: Send control commands to a running execution (pause, resume, stop)
      parameters:
        - name: runId
          in: path
          required: true
          schema:
            type: string
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              properties:
                action:
                  type: string
                  enum: [pause, resume, stop]
                  description: Control action to perform
                target:
                  type: integer
                  description: Optional target superstep for time travel
              required: [action]
              example:
                action: pause
      responses:
        '200':
          description: Command accepted
          content:
            application/json:
              schema:
                type: object
                properties:
                  status:
                    type: string
                    example: "paused"
        '400':
          description: Invalid command or run not controllable
        '404':
          description: Run not found
        '501':
          description: Command not implemented

  /api/tests:
    get:
      tags: [tests]
      summary: List test suites
      description: Returns all registered test suites
      responses:
        '200':
          description: List of test suites
          content:
            application/json:
              schema:
                type: object
                properties:
                  suites:
                    type: array
                    items:
                      $ref: '#/components/schemas/TestSuite'

    post:
      tags: [tests]
      summary: Register a new test suite
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/TestSuite'
      responses:
        '200': {description: Suite created}
        '400': {description: Invalid suite}
        '409': {description: Suite ID already exists}

  /api/tests/{suiteId}:
    parameters:
      - $ref: '#/components/parameters/SuiteID'
    get:
      tags: [tests]
      summary: Get a suite
      responses:
        '200': {description: Registered suite}
        '404': {description: Unknown suite}
    put:
      tags: [tests]
      summary: Replace a suite at this ID
      requestBody:
        required: true
        content:
          application/json:
            schema:
              $ref: '#/components/schemas/TestSuite'
      responses:
        '200': {description: Suite stored}
        '400': {description: Invalid suite}
    delete:
      tags: [tests]
      summary: Remove the suite definition
      responses:
        '200': {description: Suite removed}

  /api/tests/{suiteId}/run:
    parameters:
      - $ref: '#/components/parameters/SuiteID'
    post:
      tags: [tests]
      summary: Run selected cases or send an empty JSON object for all
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              properties:
                tests: {type: array, items: {type: string}}
                tags: {type: array, items: {type: string}}
                parallel: {type: integer}
                update_golden: {type: boolean}
      responses:
        '200':
          description: Completed results in suite order
          content:
            application/json:
              schema:
                type: object
                properties:
                  total_tests: {type: integer}
                  passed: {type: integer}
                  failed: {type: integer}
                  errors: {type: integer}
                  results:
                    type: array
                    items:
                      $ref: '#/components/schemas/TestResult'
        '400': {description: Invalid request}
        '404': {description: Unknown suite}

  /api/tests/{suiteId}/history:
    parameters:
      - $ref: '#/components/parameters/SuiteID'
    get:
      tags: [tests]
      summary: Get one case history
      parameters:
        - {name: test, in: query, required: true, schema: {type: string}}
      responses:
        '200': {description: Case history}
        '404': {description: No history}

  /api/tests/{suiteId}/compare:
    parameters:
      - $ref: '#/components/parameters/SuiteID'
    post:
      tags: [tests]
      summary: Compare two test runs in one suite
      requestBody:
        required: true
        content:
          application/json:
            schema:
              type: object
              required: [base_run_id, compare_run_id]
              properties:
                base_run_id: {type: string}
                compare_run_id: {type: string}
      responses:
        '200': {description: Comparison}
        '404': {description: Unknown test run}

  /ws:
    get:
      tags: [websocket]
      summary: WebSocket connection
      description: |
        Establishes a WebSocket connection for real-time event streaming.
        
        **Message Types:**
        - event: Execution events (node_start, node_complete, etc.)
        - lifecycle: Run lifecycle events (started, completed, failed)
        - state: State update notifications
        
        **Subscription:**
        Send a message to subscribe to specific runs:
        ` + "```json" + `
        {
          "type": "subscribe",
          "run_id": "abc123"
        }
        ` + "```" + `
      responses:
        '101':
          description: WebSocket connection established
        '400':
          description: Invalid WebSocket request

components:
  parameters:
    SuiteID: {name: suiteId, in: path, required: true, schema: {type: string}}
  schemas:
    RunStatus:
      type: string
      enum: [pending, running, completed, failed, paused, waiting, canceled, denied, reconciliation_required, closed]
      description: Denied and closed runs remain stopped. Reconciliation requires checking the receiving service.

    RunSummary:
      type: object
      properties:
        id:
          type: string
        graph_id:
          type: string
        status:
          $ref: '#/components/schemas/RunStatus'
        start_time:
          type: string
          format: date-time
        end_time:
          type: string
          format: date-time
          nullable: true
        truncated:
          type: boolean
          description: Earlier events have been evicted
        review:
          type: object
          description: Pending graph interrupt requiring a host decision
          properties:
            durable:
              type: boolean
              description: The checkpoint store accepted this pause

    RunDetails:
      allOf:
        - $ref: '#/components/schemas/RunSummary'
        - type: object
          properties:
            events:
              type: array
              items:
                $ref: '#/components/schemas/Event'

    Event:
      type: object
      properties:
        id:
          type: string
        run_id:
          type: string
        attempt:
          type: integer
          minimum: 1
          description: Process-local invocation sequence when available
        type:
          type: string
          example: interrupt
          description: Includes graph_start, graph_complete, graph_error, checkpoint, checkpoint_load, checkpoint_error, interrupt, resume, review_denied, reconciliation_required and review_closed
        timestamp:
          type: string
          format: date-time
        node:
          type: string
          nullable: true
        superstep:
          type: integer
        payload:
          type: object
          properties:
            metadata:
              type: object
              description: Interrupts report phase, pending count and durability. Review outcomes report phase and count only.
              additionalProperties: true
            est_cost_usd:
              type: number
            total_tokens:
              type: integer
            model_name:
              type: string
            error:
              type: string

    Analytics:
      type: object
      properties:
        status:
          $ref: '#/components/schemas/RunStatus'
        truncated:
          type: boolean
          description: Totals cover only retained events
        run_id:
          type: string
        graph_id:
          type: string
        total_cost:
          type: number
          description: Total cost in USD
        total_tokens:
          type: integer
        cost_by_model:
          type: object
          additionalProperties:
            type: number
        cost_by_node:
          type: object
          additionalProperties:
            type: number
        node_metrics:
          type: object
          additionalProperties:
            $ref: '#/components/schemas/NodeMetrics'
        bottlenecks:
          type: array
          items:
            $ref: '#/components/schemas/Bottleneck'

    NodeMetrics:
      type: object
      properties:
        execution_count:
          type: integer
        total_duration:
          type: number
          description: Total duration in seconds
        avg_duration:
          type: number
        max_duration:
          type: number
        min_duration:
          type: number

    Bottleneck:
      type: object
      properties:
        node:
          type: string
        type:
          type: string
          enum: [slow, expensive]
        value:
          type: number
        unit:
          type: string

    TestSuite:
      type: object
      required: [id, graph_id, tests]
      properties:
        id: {type: string, minLength: 1}
        name: {type: string}
        graph_id: {type: string, minLength: 1}
        tests:
          type: array
          minItems: 1
          items:
            $ref: '#/components/schemas/TestCase'

    TestCase:
      type: object
      required: [name]
      properties:
        name: {type: string, minLength: 1}
        input: {type: object}
        expected: {type: object}
        timeout: {type: integer, minimum: 0, description: Timeout in nanoseconds}
        tags: {type: array, items: {type: string}}

    TestResult:
      type: object
      properties:
        id: {type: string}
        test_name: {type: string}
        status: {type: string, enum: [passed, failed, skipped, error]}
        actual: {type: object, nullable: true}
        expected: {type: object, nullable: true}
        duration: {type: integer, description: Duration in nanoseconds}
`
}
